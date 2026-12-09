package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// ==================== 1. 滑动窗口限流（ZSet + Lua） ====================
// 适用：单用户 / 单 IP 精准防刷（严格限制任意连续 windowMs 内不超过 limit 次）
// KEYS[1]: 限流 key
// ARGV[1]: 当前毫秒时间戳 nowMs
// ARGV[2]: 窗口长度 windowMs
// ARGV[3]: 窗口内上限 limit
// ARGV[4]: 本次请求唯一成员名 reqID（防止同一毫秒多个请求覆盖同一个 member）
var slidingWindowScript = redis.NewScript(`
local key    = KEYS[1]
local now    = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local limit  = tonumber(ARGV[3])
local member = ARGV[4]

redis.call("ZREMRANGEBYSCORE", key, 0, now - window)
local count = redis.call("ZCARD", key)
if count >= limit then
	return 0
end

redis.call("ZADD", key, now, member)
redis.call("PEXPIRE", key, window)
return 1
`)

type SlidingWindowLimiter struct {
	rdb    *redis.Client
	window time.Duration
	limit  int
	seq    atomic.Int64
}

func (l *SlidingWindowLimiter) Allow(ctx context.Context, key string) (bool, error) {
	nowMs := time.Now().UnixMilli()
	member := fmt.Sprintf("%d-%d", nowMs, l.seq.Add(1))
	res, err := slidingWindowScript.Run(ctx, l.rdb, []string{key},
		nowMs, l.window.Milliseconds(), l.limit, member).Int()
	return res == 1, err
}

// ==================== 2. 令牌桶限流（Hash 2 字段 + Lua） ====================
// 适用：高 QPS 接口/全站限流，内存恒定 O(1)，允许短时突发 capacity 次
// KEYS[1]: 限流 key（Hash 存 tokens 与 last_ms）
// ARGV[1]: nowMs（当前毫秒）
// ARGV[2]: capacity（桶容量 / 允许最大突发）
// ARGV[3]: ratePerSec（每秒补充几个令牌）
var tokenBucketScript = redis.NewScript(`
local key      = KEYS[1]
local now      = tonumber(ARGV[1])
local capacity = tonumber(ARGV[2])
local rate     = tonumber(ARGV[3])

local data = redis.call("HMGET", key, "tokens", "last_ms")
local tokens  = tonumber(data[1])
local last_ms = tonumber(data[2])

if not tokens then
	tokens  = capacity
	last_ms = now
else
	local elapsed_sec = math.max(0, (now - last_ms) / 1000.0)
	tokens = math.min(capacity, tokens + elapsed_sec * rate)
	last_ms = now
end

if tokens < 1 then
	return 0
end

tokens = tokens - 1
redis.call("HSET", key, "tokens", tokens, "last_ms", last_ms)
-- 桶完全回满所需时间 * 2 作为过期兜底，避免冷 key 长期占内存
local ttl_ms = math.ceil((capacity / rate) * 2000)
redis.call("PEXPIRE", key, ttl_ms)
return 1
`)

type TokenBucketLimiter struct {
	rdb        *redis.Client
	capacity   int
	ratePerSec float64
}

func (l *TokenBucketLimiter) Allow(ctx context.Context, key string) (bool, error) {
	res, err := tokenBucketScript.Run(ctx, l.rdb, []string{key},
		time.Now().UnixMilli(), l.capacity, l.ratePerSec).Int()
	return res == 1, err
}

// ==================== 3. GCRA 限流（单 String 存 TAT + Lua） ====================
// 数学上与令牌桶完全等价，但只存 1 个整数时间戳 TAT（理论下次到达时间），更省内存！
// 还能精确算出被拒绝时需要等待多少毫秒（retryAfterMs）。
// KEYS[1]: 限流 key（普通 String，值 = tat 毫秒时间戳）
// ARGV[1]: nowMs（当前毫秒）
// ARGV[2]: emissionMs（单个请求间隔，如 10 QPS -> 100ms）
// ARGV[3]: burst（允许最大突发个数，容忍透支 = burst * emissionMs）
// 返回数组: {allowed(1或0), retryAfterMs}
var gcraScript = redis.NewScript(`
local key        = KEYS[1]
local now        = tonumber(ARGV[1])
local emission   = tonumber(ARGV[2])
local burst      = tonumber(ARGV[3])
local tolerance  = emission * burst

local tat = tonumber(redis.call("GET", key))
if not tat or tat < now then
	tat = now
end

local new_tat  = tat + emission
local allow_at = new_tat - tolerance

if now < allow_at then
	return {0, allow_at - now}
end

redis.call("SET", key, new_tat, "PX", math.max(1, new_tat - now))
return {1, 0}
`)

type GCRALimiter struct {
	rdb        *redis.Client
	emissionMs int64 // 每隔多少毫秒放行 1 个（例如 100ms = 10 QPS）
	burst      int64 // 允许瞬时突发个数
}

func (l *GCRALimiter) Allow(ctx context.Context, key string) (allowed bool, retryAfter time.Duration, err error) {
	vals, err := gcraScript.Run(ctx, l.rdb, []string{key},
		time.Now().UnixMilli(), l.emissionMs, l.burst).Int64Slice()
	if err != nil {
		return false, 0, err
	}
	return vals[0] == 1, time.Duration(vals[1]) * time.Millisecond, nil
}

// ==================== 4. 并发对照实测 ====================

func runConcurrentTest(name string, allowFn func() (bool, time.Duration, error)) {
	const burstReqs = 10 // 一瞬间并发砸入 10 个请求（限额为 5）
	var ok1, rej1 atomic.Int64
	var sampleRetry atomic.Int64

	var wg sync.WaitGroup
	start := make(chan struct{})
	for range burstReqs {
		wg.Go(func() {
			<-start
			ok, retry, err := allowFn()
			if err != nil {
				log.Printf("%s err: %v", name, err)
				return
			}
			if ok {
				ok1.Add(1)
			} else {
				rej1.Add(1)
				if retry > 0 {
					sampleRetry.Store(retry.Milliseconds())
				}
			}
		})
	}
	close(start)
	wg.Wait()

	// 休眠 350ms 后再发 5 个请求，观察窗口/令牌恢复情况
	time.Sleep(350 * time.Millisecond)
	var ok2, rej2 atomic.Int64
	for range 5 {
		ok, _, _ := allowFn()
		if ok {
			ok2.Add(1)
		} else {
			rej2.Add(1)
		}
	}

	extra := ""
	if sampleRetry.Load() > 0 {
		extra = fmt.Sprintf(" | 精确退避建议=%dms", sampleRetry.Load())
	}
	fmt.Printf("%-14s | 瞬时10并发: 放行=%d 拒绝=%d%s | 歇350ms后再发5次: 放行=%d 拒绝=%d\n",
		name, ok1.Load(), rej1.Load(), extra, ok2.Load(), rej2.Load())
}

func main() {
	rdb := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:6379",
		DB:           9,
		DialTimeout:  500 * time.Millisecond,
		ReadTimeout:  200 * time.Millisecond,
		WriteTimeout: 200 * time.Millisecond,
		MaxRetries:   0,
		PoolSize:     32,
	})
	defer func() {
		_ = rdb.FlushDB(context.Background()).Err()
		_ = rdb.Close()
	}()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("连接 Redis 失败: %v", err)
	}

	fmt.Println("=== 3 种分布式限流算法实测（瞬时额度=5，速率=10次/秒，即每100ms恢复1个）===")
	fmt.Println()

	// 1. 滑动窗口：500ms 窗口内最多 5 次（歇 350ms 还没滑出 500ms 窗口，所以仍全部拒绝！）
	sw := &SlidingWindowLimiter{rdb: rdb, window: 500 * time.Millisecond, limit: 5}
	runConcurrentTest("1. 滑动窗口", func() (bool, time.Duration, error) {
		ok, err := sw.Allow(ctx, "rl:sw:u1001")
		return ok, 0, err
	})

	// 2. 令牌桶：容量 5，速率 10/秒（歇 350ms 匀速补回 3 个令牌 -> 放行 3 次、拒绝 2 次！）
	tb := &TokenBucketLimiter{rdb: rdb, capacity: 5, ratePerSec: 10}
	runConcurrentTest("2. 令牌桶", func() (bool, time.Duration, error) {
		ok, err := tb.Allow(ctx, "rl:tb:u1001")
		return ok, 0, err
	})

	// 3. GCRA：间隔 100ms（10/秒），允许突发 5（与令牌桶完全等价：歇 350ms 同样放行 3 次、拒绝 2 次！）
	gcra := &GCRALimiter{rdb: rdb, emissionMs: 100, burst: 5}
	runConcurrentTest("3. GCRA", func() (bool, time.Duration, error) {
		return gcra.Allow(ctx, "rl:gcra:u1001")
	})
}
