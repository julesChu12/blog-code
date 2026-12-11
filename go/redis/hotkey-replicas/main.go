package main

import (
	"context"
	"fmt"
	"log"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

const replicaCount = 10

// ---------------- 1. Redis Cluster CRC16 槽位计算（用于直观对比命名） ----------------

func crc16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func hashSlot(key string) int {
	if s := strings.IndexByte(key, '{'); s != -1 {
		if e := strings.IndexByte(key[s+1:], '}'); e > 0 {
			key = key[s+1 : s+1+e]
		}
	}
	return int(crc16([]byte(key))) % 16384
}

// ---------------- 2. 热 Key 多副本读写封装 ----------------

type HotKeyStore struct {
	rdb      *redis.Client
	replicas int
	hits     []atomic.Int64 // 统计每个副本分摊到的请求次数
}

func NewHotKeyStore(rdb *redis.Client, replicas int) *HotKeyStore {
	return &HotKeyStore{
		rdb:      rdb,
		replicas: replicas,
		hits:     make([]atomic.Int64, replicas),
	}
}

// 正确命名：绝不加 {skuID}，让 10 份副本散落到不同槽、不同分片
func (s *HotKeyStore) replicaKey(skuID string, idx int) string {
	return fmt.Sprintf("sku:detail:%s:%d", skuID, idx)
}

// 写入/预热全部 10 份副本：用 Pipeline 批量写，每份 TTL 加随机抖动防同时过期
func (s *HotKeyStore) SetAll(ctx context.Context, skuID, val string, baseTTL time.Duration) error {
	pipe := s.rdb.Pipeline()
	for i := range s.replicas {
		jitter := time.Duration(rand.IntN(60)) * time.Second
		pipe.Set(ctx, s.replicaKey(skuID, i), val, baseTTL+jitter)
	}
	_, err := pipe.Exec(ctx)
	return err
}

// 读热 Key：随机挑 1 份副本读取，把单分片流量均摊成 1/10
func (s *HotKeyStore) Get(ctx context.Context, skuID string) (string, error) {
	idx := rand.IntN(s.replicas)
	s.hits[idx].Add(1)
	return s.rdb.Get(ctx, s.replicaKey(skuID, idx)).Result()
}

// 改价失效：必须循环删全部 10 份副本！
// 注意：Cluster 下不要写 rdb.Del(ctx, k0, k1, ..., k9) 单条多 key DEL（会报 CROSSSLOT），
// 要在 Pipeline 里拆成 10 条独立 Del，由 ClusterClient 自动路由到各自所在的分片。
func (s *HotKeyStore) InvalidateAll(ctx context.Context, skuID string) error {
	pipe := s.rdb.Pipeline()
	for i := range s.replicas {
		pipe.Del(ctx, s.replicaKey(skuID, i))
	}
	_, err := pipe.Exec(ctx)
	return err
}

func main() {
	skuID := "1001"

	// 1. 先直观对比：错误命名 vs 正确命名在 Cluster 16384 槽里的分布
	fmt.Println("=== 1. Cluster 槽位分布对比（假设 8 主分片，每分片管 2048 个槽） ===")
	fmt.Print("错误命名 sku:{1001}:0..9 -> 槽号(分片): ")
	for i := range replicaCount {
		k := fmt.Sprintf("sku:{%s}:%d", skuID, i)
		sl := hashSlot(k)
		fmt.Printf("%d(#%d) ", sl, sl/2048)
	}
	fmt.Println()

	fmt.Print("正确命名 sku:detail:1001:0..9 -> 槽号(分片): ")
	for i := range replicaCount {
		k := fmt.Sprintf("sku:detail:%s:%d", skuID, i)
		sl := hashSlot(k)
		fmt.Printf("%d(#%d) ", sl, sl/2048)
	}
	fmt.Println()
	fmt.Println()

	// 2. 连本机真实 Redis 8.4.2（db 9）实跑 10 副本写入 -> 2000 并发读 -> 批量失效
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
	store := NewHotKeyStore(rdb, replicaCount)
	defer func() {
		_ = store.InvalidateAll(context.Background(), skuID)
		_ = rdb.Close()
	}()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("连接 Redis 失败: %v", err)
	}

	// Step A: 写入 10 份副本
	if err := store.SetAll(ctx, skuID, `{"sku":"1001","price":9900}`, 5*time.Minute); err != nil {
		log.Fatalf("SetAll: %v", err)
	}

	// Step B: 2000 次并发读请求，观察 10 份副本各自扛了多少流量
	const totalReads = 2000
	var wg sync.WaitGroup
	var okCount atomic.Int64
	for range totalReads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.Get(ctx, skuID); err == nil {
				okCount.Add(1)
			}
		}()
	}
	wg.Wait()

	fmt.Printf("=== 2. 真实 Redis 实测：%d 次并发读均摊到 %d 份副本（全部命中=%d） ===\n",
		totalReads, replicaCount, okCount.Load())
	for i := range replicaCount {
		fmt.Printf("  副本 #%d (%s): %d 次\n", i, store.replicaKey(skuID, i), store.hits[i].Load())
	}

	// Step C: 运营改价，一次性失效全部 10 份副本
	if err := store.InvalidateAll(ctx, skuID); err != nil {
		log.Fatalf("InvalidateAll: %v", err)
	}
	remain, _ := rdb.Exists(ctx,
		store.replicaKey(skuID, 0),
		store.replicaKey(skuID, 5),
		store.replicaKey(skuID, 9),
	).Result()
	fmt.Printf("\n=== 3. 改价 InvalidateAll 后，抽查副本存活数 = %d（已全部清零） ===\n", remain)
}
