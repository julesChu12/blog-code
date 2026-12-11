package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	mathrand "math/rand/v2"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// ---------------- 1. 两个原子 Lua 脚本 ----------------

var unlockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
else
	return 0
end
`)

var renewScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("PEXPIRE", KEYS[1], ARGV[2])
else
	return 0
end
`)

func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------------- 2. 生产级分布式锁（带阻塞退避重试 + Watchdog 续期） ----------------

type RedisLock struct {
	rdb        *redis.Client
	key        string
	token      string
	ttl        time.Duration
	renewCount atomic.Int64 // 记录续期次数

	cancel context.CancelFunc
	done   chan struct{}
}

// LockWithRetry：带随机退避重试的阻塞加锁，直到抢到锁或 ctx 超时
func LockWithRetry(ctx context.Context, rdb *redis.Client, key string, ttl time.Duration, enableWatchdog bool) (*RedisLock, error) {
	token := newToken()
	for {
		ok, err := rdb.SetNX(ctx, key, token, ttl).Result()
		if err != nil {
			return nil, err
		}
		if ok {
			l := &RedisLock{
				rdb:   rdb,
				key:   key,
				token: token,
				ttl:   ttl,
			}
			if enableWatchdog {
				wdCtx, cancel := context.WithCancel(context.Background())
				l.cancel = cancel
				l.done = make(chan struct{})
				go l.watchdog(wdCtx)
			}
			return l, nil
		}

		// 随机抖动退避 5~15ms，避免几十个协程同一毫秒疯狂打 Redis 形成惊群
		wait := time.Duration(5+mathrand.IntN(10)) * time.Millisecond
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

func (l *RedisLock) watchdog(ctx context.Context) {
	defer close(l.done)
	ticker := time.NewTicker(l.ttl / 3)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			renewCtx, cancel := context.WithTimeout(ctx, l.ttl/3)
			res, err := renewScript.Run(renewCtx, l.rdb, []string{l.key}, l.token, l.ttl.Milliseconds()).Int()
			cancel()
			if err != nil || res == 0 {
				return
			}
			l.renewCount.Add(1)
		}
	}
}

func (l *RedisLock) Unlock(ctx context.Context) (bool, error) {
	if l.cancel != nil {
		l.cancel()
		<-l.done
	}
	res, err := unlockScript.Run(ctx, l.rdb, []string{l.key}, l.token).Int()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}

// ---------------- 3. 共享钱包（含并发冲突统计，用来真实抓出“同时进临界区”和“余额算错”） ----------------

type Wallet struct {
	balance       int64        // 在临界区内由分布式锁保护；用 atomic 读写避免触发 -race 报错以便真实观察业务错账
	inFlight      atomic.Int64 // 当前有多少个协程正在进入临界区（即同时在读余额、干活、写回扣减余额的非原子区间）
	maxConcurrent atomic.Int64 // 记录临界区内最大并发数（即同时在读余额、干活、写回扣减余额的非原子区间的协程数）
	conflicts     atomic.Int64 // 同一时刻 >1 个协程同时操作钱包的违规次数
}

func newWallet(initBalance int64) *Wallet {
	return &Wallet{balance: initBalance}
}

// 模拟真实“读余额 -> 耗时业务(如调外部支付/慢SQL) -> 写回扣减余额”
func (w *Wallet) deduct(amount int64, workTime time.Duration) {
	cur := w.inFlight.Add(1)
	if cur > 1 {
		w.conflicts.Add(1)
	}
	for {
		old := w.maxConcurrent.Load()
		if cur <= old || w.maxConcurrent.CompareAndSwap(old, cur) {
			break
		}
	}

	// 经典的“先读 -> 干活 -> 再写回”非原子区间
	bal := atomic.LoadInt64(&w.balance)
	time.Sleep(workTime)
	atomic.StoreInt64(&w.balance, bal-amount)

	w.inFlight.Add(-1)
}

// ---------------- 4. 三组真并发压测 ----------------

// 压测 1：无任何分布式锁，30 个并发协程同时扣款
func bench1NoLock() {
	const workers = 30
	wallet := newWallet(1000)

	var wg sync.WaitGroup
	start := make(chan struct{})
	for range workers {
		wg.Go(func() {
			<-start
			wallet.deduct(10, 10*time.Millisecond)
		})
	}
	close(start) // 此处开启 30 个协程同时扣款
	wg.Wait()

	fmt.Printf("1. 无锁裸奔 (%d并发各扣10)        | 期望余额=700 实际余额=%4d | 临界区最大并发=%2d | 冲突次数=%2d\n",
		workers, atomic.LoadInt64(&wallet.balance), wallet.maxConcurrent.Load(), wallet.conflicts.Load())
}

// 压测 2：烂锁并发（直接 SetNX+DEL，无 token 校验、无看门狗），TTL=60ms 但业务耗时 40~110ms
func bench2BadLock(ctx context.Context, rdb *redis.Client) {
	const (
		key     = "lock:bench:bad"
		workers = 15
		ttl     = 60 * time.Millisecond
	)
	_ = rdb.Del(ctx, key).Err()
	wallet := newWallet(1000)

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range workers {
		id := i
		wg.Go(func() {
			<-start
			// 抢烂锁（不带唯一 token）
			for {
				ok, err := rdb.SetNX(ctx, key, "1", ttl).Result()
				if err == nil && ok {
					break
				}
				time.Sleep(time.Duration(5+mathrand.IntN(10)) * time.Millisecond)
			}
			// 部分请求触发慢查询（90~110ms > 60ms TTL），锁半路过期 + 结束后误删别人的锁！
			work := 35 * time.Millisecond
			if id%3 == 0 {
				work = 100 * time.Millisecond
			}
			wallet.deduct(10, work)
			_ = rdb.Del(ctx, key).Err() // 烂解锁：直接 DEL，误删正在持锁的别人的锁！
		})
	}
	close(start)
	wg.Wait()
	_ = rdb.Del(ctx, key).Err()

	fmt.Printf("2. 烂锁并发 (无token/无续期)     | 期望余额=850 实际余额=%4d | 临界区最大并发=%2d | 冲突次数=%2d\n",
		atomic.LoadInt64(&wallet.balance), wallet.maxConcurrent.Load(), wallet.conflicts.Load())
}

// 压测 3：标准分布式锁（唯一 token + Lua 验身份解锁 + Watchdog 自动续期 + 退避抢锁）
func bench3GoodLockWithWatchdog(ctx context.Context, rdb *redis.Client) {
	const (
		key     = "lock:bench:good"
		workers = 15
		ttl     = 60 * time.Millisecond
	)
	_ = rdb.Del(ctx, key).Err()
	wallet := newWallet(1000)
	var totalRenews atomic.Int64

	gBefore := runtime.NumGoroutine()

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range workers {
		id := i
		wg.Go(func() {
			<-start

			lockCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			lock, err := LockWithRetry(lockCtx, rdb, key, ttl, true)
			if err != nil {
				log.Printf("worker %d lock err: %v", id, err)
				return
			}

			// 完全相同的慢业务分布（1/3 的请求跑 100ms，远超 60ms TTL！）
			work := 35 * time.Millisecond
			if id%3 == 0 {
				work = 100 * time.Millisecond
			}
			wallet.deduct(10, work)

			_, _ = lock.Unlock(ctx)
			totalRenews.Add(lock.renewCount.Load())
		})
	}
	close(start)
	wg.Wait()

	gAfter := runtime.NumGoroutine()
	fmt.Printf("3. 标准锁+看门狗 (完全同负载)    | 期望余额=850 实际余额=%4d | 临界区最大并发=%2d | 冲突次数=%2d | 续期=%d次 | 协程前后=%d->%d\n",
		atomic.LoadInt64(&wallet.balance), wallet.maxConcurrent.Load(), wallet.conflicts.Load(),
		totalRenews.Load(), gBefore, gAfter)
}

func main() {
	rdb := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:6379",
		DB:           9,
		DialTimeout:  500 * time.Millisecond,
		ReadTimeout:  200 * time.Millisecond,
		WriteTimeout: 200 * time.Millisecond,
		MaxRetries:   -1, // -1 禁用自动重试（0 会触发默认 3 次）
		PoolSize:     64,
		MinIdleConns: 16,
	})
	defer func() {
		_ = rdb.Del(context.Background(), "lock:bench:bad", "lock:bench:good").Err()
		_ = rdb.Close()
	}()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("连接 Redis 失败: %v", err)
	}

	fmt.Println("=== 真实高并发扣款压测：临界区互斥 & 余额一致性对比 ===")
	fmt.Println()
	// bench1NoLock()
	// bench2BadLock(ctx, rdb)
	bench3GoodLockWithWatchdog(ctx, rdb)
}
