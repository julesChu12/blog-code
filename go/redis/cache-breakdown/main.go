package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
)

const (
	skuID       = "1001"
	skuKey      = "sku:detail:" + skuID
	concurrency = 200
	dbLatency   = 50 * time.Millisecond
)

type fakeDB struct {
	hits atomic.Int64
}

func (db *fakeDB) querySKU(ctx context.Context, skuID string) (string, error) {
	db.hits.Add(1)
	select {
	case <-time.After(dbLatency):
		return fmt.Sprintf(`{"sku":"%s","price":9900}`, skuID), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func newRedisClient() *redis.Client {
	return redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:6379",
		DB:           9, // 独立实验 DB，退出仅删除本示例创建的 key
		DialTimeout:  500 * time.Millisecond,
		ReadTimeout:  200 * time.Millisecond,
		WriteTimeout: 200 * time.Millisecond,
		MaxRetries:   -1, // -1 禁用自动重试（0 会触发默认 3 次）
		PoolSize:     64,
		MinIdleConns: 16,
		PoolTimeout:  500 * time.Millisecond,
	})
}

// 场景 1：无防护 Cache-Aside 裸奔
func getWithoutSF(ctx context.Context, rdb *redis.Client, db *fakeDB) (string, error) {
	val, err := rdb.Get(ctx, skuKey).Result()
	if err == nil {
		return val, nil
	}
	if !errors.Is(err, redis.Nil) {
		return "", fmt.Errorf("redis err: %w", err)
	}
	val, err = db.querySKU(ctx, skuID)
	if err != nil {
		return "", err
	}
	_ = rdb.Set(ctx, skuKey, val, time.Minute).Err()
	return val, nil
}

// 场景 2/3：错误用法——把第 1 个请求的 ctx 直接带进 singleflight
func getWithSFBadCtx(ctx context.Context, rdb *redis.Client, db *fakeDB, sf *singleflight.Group) (string, error) {
	val, err := rdb.Get(ctx, skuKey).Result()
	if err == nil {
		return val, nil
	}
	if !errors.Is(err, redis.Nil) {
		return "", fmt.Errorf("redis err: %w", err)
	}
	v, err, _ := sf.Do(skuKey, func() (any, error) {
		// 坑：直接复用第 1 个调用者的 ctx，它一取消全员陪葬！
		res, err := db.querySKU(ctx, skuID)
		if err != nil {
			return "", err
		}
		_ = rdb.Set(ctx, skuKey, res, time.Minute).Err()
		return res, nil
	})
	if err != nil {
		return "", err
	}
	return v.(string), nil
}

// 场景 4：生产正解——DoChan + context.WithoutCancel + 独立 DB 超时
func getWithSFGood(ctx context.Context, rdb *redis.Client, db *fakeDB, sf *singleflight.Group) (string, error) {
	val, err := rdb.Get(ctx, skuKey).Result()
	if err == nil {
		return val, nil
	}
	if !errors.Is(err, redis.Nil) {
		return "", fmt.Errorf("redis err: %w", err)
	}
	ch := sf.DoChan(skuKey, func() (any, error) {
		dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()

		res, err := db.querySKU(dbCtx, skuID)
		if err != nil {
			return "", err
		}
		_ = rdb.Set(dbCtx, skuKey, res, time.Minute).Err()
		return res, nil
	})

	select {
	case res := <-ch:
		if res.Err != nil {
			return "", res.Err
		}
		return res.Val.(string), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func runBurst(name string, rdb *redis.Client, firstTimeout time.Duration, fn func(context.Context, *fakeDB) (string, error)) {
	bg := context.Background()
	if err := rdb.Del(bg, skuKey).Err(); err != nil {
		log.Fatalf("del key: %v", err)
	}

	db := &fakeDB{}
	var okCount, errCount atomic.Int64
	start := time.Now()

	var wg sync.WaitGroup
	// 先放第 1 个请求确保它抢到 singleflight 领跑位
	leaderReady := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		ctx, cancel := context.WithTimeout(bg, firstTimeout)
		defer cancel()
		close(leaderReady)
		if _, err := fn(ctx, db); err == nil {
			okCount.Add(1)
		} else {
			errCount.Add(1)
		}
	}()
	<-leaderReady
	time.Sleep(2 * time.Millisecond) // 让第 1 个协程先进入 DB 查询

	for i := 1; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(bg, 2*time.Second)
			defer cancel()
			if _, err := fn(ctx, db); err == nil {
				okCount.Add(1)
			} else {
				errCount.Add(1)
			}
		}()
	}
	wg.Wait()

	fmt.Printf("%-34s | 成功=%3d 失败=%3d | DB回源=%3d次 | 总耗时=%v\n",
		name, okCount.Load(), errCount.Load(), db.hits.Load(), time.Since(start).Round(time.Millisecond))
}

func main() {
	rdb := newRedisClient()
	defer func() {
		_ = rdb.Del(context.Background(), skuKey).Err()
		_ = rdb.Close()
	}()

	if err := rdb.Ping(context.Background()).Err(); err != nil {
		log.Fatalf("连接 Redis 失败: %v", err)
	}

	fmt.Printf("压测条件：%d 并发请求刚过期的爆款 %s（模拟 DB 耗时 %v）\n\n", concurrency, skuKey, dbLatency)

	// 1. 裸奔
	runBurst("1. 无防护裸奔", rdb, 2*time.Second, func(ctx context.Context, db *fakeDB) (string, error) {
		return getWithoutSF(ctx, rdb, db)
	})

	// 2. 正常加 singleflight
	var sf2 singleflight.Group
	runBurst("2. singleflight 正常合并", rdb, 2*time.Second, func(ctx context.Context, db *fakeDB) (string, error) {
		return getWithSFGood(ctx, rdb, db, &sf2)
	})

	// 3. 领跑请求 15ms 超时取消，未隔离 ctx -> 全员陪葬！
	var sf3 singleflight.Group
	runBurst("3. 错误: 领跑取消连累全员", rdb, 15*time.Millisecond, func(ctx context.Context, db *fakeDB) (string, error) {
		return getWithSFBadCtx(ctx, rdb, db, &sf3)
	})

	// 4. 领跑请求 15ms 超时取消，DoChan + WithoutCancel -> 仅领跑退出，199 人全成功！
	var sf4 singleflight.Group
	runBurst("4. 正解: DoChan+WithoutCancel", rdb, 15*time.Millisecond, func(ctx context.Context, db *fakeDB) (string, error) {
		return getWithSFGood(ctx, rdb, db, &sf4)
	})
}
