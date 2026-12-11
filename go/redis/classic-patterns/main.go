package main

import (
	"context"
	"fmt"
	"log"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// ==================== 1. Bitmap：用户月度签到 & 多日留存活跃 ====================

func demo1BitmapSignInAndDAU(ctx context.Context, rdb *redis.Client) {
	fmt.Println("=== 1. Bitmap：用户月度签到 & 连续两日活跃用户 ===")

	// 1A. 按单用户建月度 Bitmap（1 个月 31 位，固定几字节，彻底避开稀疏雪花 ID 变大 Key 坑！）
	signKey := "sign:202612:user:1001"
	for _, day := range []int64{1, 2, 3, 8, 9} {
		_ = rdb.SetBit(ctx, signKey, day-1, 1).Err() // 0-based: 第 1 天 -> offset 0
	}
	totalDays, _ := rdb.BitCount(ctx, signKey, nil).Result()
	day9Signed, _ := rdb.GetBit(ctx, signKey, 8).Result()
	memBytes, _ := rdb.MemoryUsage(ctx, signKey).Result()
	fmt.Printf("  用户 1001 本月累计签到=%d天 | 9号已签=%v | key 实际内存=%d B\n",
		totalDays, day9Signed == 1, memBytes)

	// 1B. 按天统计日活（仅限紧凑自增 UID），用 BITOP AND 算两天都活跃的留存用户数
	day1Key, day2Key, bothKey := "dau:20261208", "dau:20261209", "dau:both:0809"
	for _, uid := range []int64{1, 2, 3, 5, 8} {
		_ = rdb.SetBit(ctx, day1Key, uid, 1).Err()
	}
	for _, uid := range []int64{2, 3, 8, 9} {
		_ = rdb.SetBit(ctx, day2Key, uid, 1).Err()
	}
	_ = rdb.BitOpAnd(ctx, bothKey, day1Key, day2Key).Err()
	retained, _ := rdb.BitCount(ctx, bothKey, nil).Result()
	fmt.Printf("  12/08 活跃={1,2,3,5,8} | 12/09 活跃={2,3,8,9} -> 两日均活跃(BITOP AND)=%d人（期望 3）\n\n", retained)
}

// ==================== 2. HyperLogLog：千万级页面 UV 去重与多天合并 ====================

func demo2HyperLogLogUV(ctx context.Context, rdb *redis.Client) {
	fmt.Println("=== 2. HyperLogLog：10,000 独立用户（含 5,000 重复访问）UV 去重 ===")

	day1UV, day2UV, mergedUV := "uv:home:20261208", "uv:home:20261209", "uv:home:2days"

	// 用 Pipeline 批量写入 10,000 个独立用户 + 5,000 个重复老用户
	pipe := rdb.Pipeline()
	const batchSize = 500
	for start := 0; start < 10000; start += batchSize {
		members := make([]any, 0, batchSize)
		for i := start; i < start+batchSize; i++ {
			members = append(members, fmt.Sprintf("u:%d", i))
		}
		pipe.PFAdd(ctx, day1UV, members...)
	}
	// 故意重复写入前 5,000 个用户，验证去重
	for start := 0; start < 5000; start += batchSize {
		members := make([]any, 0, batchSize)
		for i := start; i < start+batchSize; i++ {
			members = append(members, fmt.Sprintf("u:%d", i))
		}
		pipe.PFAdd(ctx, day1UV, members...)
	}
	// 第二天新增 2,000 个新用户（u:10000 .. u:11999）+ 1,000 个老用户（u:0 .. u:999）
	for start := 10000; start < 12000; start += batchSize {
		members := make([]any, 0, batchSize)
		for i := start; i < start+batchSize; i++ {
			members = append(members, fmt.Sprintf("u:%d", i))
		}
		pipe.PFAdd(ctx, day2UV, members...)
	}
	_, _ = pipe.Exec(ctx)

	est1, _ := rdb.PFCount(ctx, day1UV).Result()
	memBytes, _ := rdb.MemoryUsage(ctx, day1UV).Result()
	errPct := math.Abs(float64(est1-10000)) / 10000.0 * 100

	_ = rdb.PFMerge(ctx, mergedUV, day1UV, day2UV).Err()
	estMerged, _ := rdb.PFCount(ctx, mergedUV).Result()

	fmt.Printf("  单日真实 UV=10000 -> PFCOUNT 估算=%d（误差 %.2f%%）| 内存占用=%d B（约 %.1f KB）\n",
		est1, errPct, memBytes, float64(memBytes)/1024)
	fmt.Printf("  两日合并真实 UV=12000 -> PFMERGE 后估算=%d\n\n", estMerged)
}

// ==================== 3. ZSet 延迟关单队列（多消费者 Lua 原子抢单不重复） ====================

// 原子取出 1 条已到期的任务并删除，防止多消费者并发拿到同一笔订单重复关单
var popDelayedOrderScript = redis.NewScript(`
local key = KEYS[1]
local now = ARGV[1]

local items = redis.call("ZRANGEBYSCORE", key, "-inf", now, "LIMIT", 0, 1)
if #items == 0 then
	return nil
end
redis.call("ZREM", key, items[1])
return items[1]
`)

func demo3ZSetDelayedCloseOrder(ctx context.Context, rdb *redis.Client) {
	fmt.Println("=== 3. ZSet 延迟关单：5 消费者并发抢 3 笔已超时订单（2 笔未到期保留）===")

	delayKey := "delay:order:close"
	nowMs := time.Now().UnixMilli()

	// 写入 3 笔已到期订单（score <= now）+ 2 笔 60 秒后才到期的订单
	_ = rdb.ZAdd(ctx, delayKey,
		redis.Z{Score: float64(nowMs - 3000), Member: "order:1001"},
		redis.Z{Score: float64(nowMs - 2000), Member: "order:1002"},
		redis.Z{Score: float64(nowMs - 1000), Member: "order:1003"},
		redis.Z{Score: float64(nowMs + 60000), Member: "order:1004"},
		redis.Z{Score: float64(nowMs + 90000), Member: "order:1005"},
	).Err()

	var (
		closedTotal atomic.Int64
		mu          sync.Mutex
		closedList  []string
		wg          sync.WaitGroup
	)

	// 5 个并发消费者协程同时抢到期订单，直到没有到期任务为止
	start := make(chan struct{})
	for c := range 5 {
		cid := c + 1
		wg.Go(func() {
			<-start
			for {
				orderID, err := popDelayedOrderScript.Run(ctx, rdb, []string{delayKey}, time.Now().UnixMilli()).Result()
				if err == redis.Nil {
					return // 没有到期订单了，本轮退出
				}
				if err != nil {
					log.Printf("consumer %d err: %v", cid, err)
					return
				}
				closedTotal.Add(1)
				mu.Lock()
				closedList = append(closedList, fmt.Sprintf("消费者#%d->%s", cid, orderID.(string)))
				mu.Unlock()
			}
		})
	}
	close(start)
	wg.Wait()

	remaining, _ := rdb.ZRange(ctx, delayKey, 0, -1).Result()
	fmt.Printf("  已关单总数=%d（绝无重复）: %v\n", closedTotal.Load(), closedList)
	fmt.Printf("  未到期仍留在队列里的订单: %v\n\n", remaining)
}

// ==================== 4. ZSet 实时热销商品榜（并发 ZINCRBY + Top 3） ====================

func demo4ZSetLeaderboard(ctx context.Context, rdb *redis.Client) {
	fmt.Println("=== 4. ZSet 实时热销榜：并发累加销量 + ZREVRANGE 拉 Top 3 ===")

	rankKey := "rank:sku:sales:20261209"
	salesPlan := map[string]int{
		"sku:iphone17":  35,
		"sku:airpods":   22,
		"sku:macbook":   18,
		"sku:cable":     50,
		"sku:keyboard":  12,
	}

	var wg sync.WaitGroup
	for sku, cnt := range salesPlan {
		s, n := sku, cnt
		for range n {
			wg.Go(func() {
				_ = rdb.ZIncrBy(ctx, rankKey, 1, s).Err()
			})
		}
	}
	wg.Wait()

	top3, _ := rdb.ZRevRangeWithScores(ctx, rankKey, 0, 2).Result()
	for i, z := range top3 {
		fmt.Printf("  第 %d 名 | %-14s | 销量=%.0f\n", i+1, z.Member, z.Score)
	}
}

func main() {
	rdb := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:6379",
		DB:           9,
		DialTimeout:  500 * time.Millisecond,
		ReadTimeout:  500 * time.Millisecond,
		WriteTimeout: 500 * time.Millisecond,
		MaxRetries:   -1, // -1 禁用自动重试（0 会触发默认 3 次）
		PoolSize:     64,
	})
	defer func() {
		_ = rdb.Del(context.Background(),
			"sign:202612:user:1001",
			"dau:20261208",
			"dau:20261209",
			"dau:both:0809",
			"uv:home:20261208",
			"uv:home:20261209",
			"uv:home:2days",
			"delay:order:close",
			"rank:sku:sales:20261209",
		).Err()
		_ = rdb.Close()
	}()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("连接 Redis 失败: %v", err)
	}

	demo1BitmapSignInAndDAU(ctx, rdb)
	demo2HyperLogLogUV(ctx, rdb)
	demo3ZSetDelayedCloseOrder(ctx, rdb)
	demo4ZSetLeaderboard(ctx, rdb)
}
