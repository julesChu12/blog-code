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
)

// ---------------- 1. 秒杀 Lua 脚本（严格遵守：先全部校验，最后统一写！） ----------------

// KEYS[1]: 库存 key，例如 seckill:stock:{sku:1001}
// KEYS[2]: 已抢买家 Set，例如 seckill:buyers:{sku:1001}  （大括号保证 Cluster 同槽！）
// ARGV[1]: userID
// 返回值: 1=预扣成功, -1=库存不足, -2=一人一单重复抢购
var seckillScript = redis.NewScript(`
if redis.call("SISMEMBER", KEYS[2], ARGV[1]) == 1 then
	return -2
end
local stock = tonumber(redis.call("GET", KEYS[1]))
if (not stock) or (stock <= 0) then
	return -1
end
redis.call("DECR", KEYS[1])
redis.call("SADD", KEYS[2], ARGV[1])
return 1
`)

// 下单落库失败 / 支付超时取消时的库存回补脚本（先确认用户确实在买家集合里再回补，保证幂等！）
var rollbackScript = redis.NewScript(`
if redis.call("SREM", KEYS[2], ARGV[1]) == 1 then
	redis.call("INCR", KEYS[1])
	return 1
end
return 0
`)

// ---------------- 2. 模拟 MySQL 订单账本（唯一索引 + stock > 0 条件更新兜底） ----------------

type OrderBook struct {
	mu      sync.Mutex
	stock   int
	orders  map[string]bool // 模拟 UNIQUE KEY uk_sku_user(sku_id, user_id)
	created int
}

func newOrderBook(initStock int) *OrderBook {
	return &OrderBook{
		stock:  initStock,
		orders: make(map[string]bool),
	}
}

// CreateOrder 模拟 MySQL 事务：
// 1. UPDATE skus SET stock = stock - 1 WHERE id = ? AND stock > 0
// 2. INSERT INTO orders(sku_id, user_id) VALUES (?, ?)  -- uk_sku_user 唯一索引兜底
func (b *OrderBook) CreateOrder(userID string, failThisUser bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if failThisUser {
		return errors.New("模拟下游落库/支付失败，触发库存回补")
	}
	if b.orders[userID] {
		return errors.New("mysql Duplicate entry: 一人一单冲突")
	}
	if b.stock <= 0 {
		return errors.New("mysql RowsAffected=0: 库存不足")
	}
	b.stock--
	b.orders[userID] = true
	b.created++
	return nil
}

// ---------------- 3. 真实高并发秒杀全链路压测 ----------------

func main() {
	const (
		initStock     = 20
		userCount     = 200 // 200 个真实用户
		clicksPerUser = 5   // 每人疯狂连点 5 次 = 1000 个并发抢购请求
		stockKey      = "seckill:stock:{sku:1001}"
		buyersKey     = "seckill:buyers:{sku:1001}"
	)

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
		_ = rdb.Del(context.Background(), stockKey, buyersKey).Err()
		_ = rdb.Close()
	}()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("连接 Redis 失败: %v", err)
	}

	// 预热库存到 Redis，并初始化内存模拟账本
	_ = rdb.Del(ctx, stockKey, buyersKey).Err()
	if err := rdb.Set(ctx, stockKey, initStock, 10*time.Minute).Err(); err != nil {
		log.Fatalf("init stock: %v", err)
	}
	ledger := newOrderBook(initStock)

	// 模拟 MQ 队列：只有 Redis 预扣成功的极少数请求，才能进入异步落库通道
	orderQueue := make(chan string, 100)
	var (
		preDeductOK       atomic.Int64 // 预扣成功次数
		soldOutCount      atomic.Int64 // 已售罄拦截次数
		dupBuyBlocked     atomic.Int64 // 一人一单拦截次数
		dbOK              atomic.Int64 // 模拟账本成单次数
		rollbackAttempted atomic.Int64 // 触发回补尝试次数
		rollbackApplied   atomic.Int64 // Redis 实际回补生效次数
	)

	// 启动异步落库消费者（模拟 MQ Consumer）
	var consumerWG sync.WaitGroup
	consumerWG.Go(func() {
		var seq int
		for userID := range orderQueue {
			seq++
			// 故意让第 3、第 10 笔落库失败，验证幂等回补 Redis 库存
			simulateFail := (seq == 3 || seq == 10)
			if err := ledger.CreateOrder(userID, simulateFail); err != nil {
				// 落库失败 -> 立刻回补 Redis 库存 + 移除买家标记，并区分“尝试”与“实际生效”
				rollbackAttempted.Add(1)
				applied, rbErr := rollbackScript.Run(ctx, rdb, []string{stockKey, buyersKey}, userID).Int()
				if rbErr != nil {
					log.Printf("rollback lua err for %s: %v", userID, rbErr)
				} else if applied == 1 {
					rollbackApplied.Add(1)
				}
				continue
			}
			dbOK.Add(1)
		}
	})

	// 发令枪：1000 个并发抢购请求同时开抢 20 件商品！
	var reqWG sync.WaitGroup
	start := make(chan struct{})
	for u := range userCount {
		userID := fmt.Sprintf("user:%03d", u)
		for range clicksPerUser {
			reqWG.Go(func() {
				<-start
				res, err := seckillScript.Run(ctx, rdb, []string{stockKey, buyersKey}, userID).Int()
				if err != nil {
					log.Printf("seckill lua err: %v", err)
					return
				}
				switch res {
				case 1:
					preDeductOK.Add(1)
					orderQueue <- userID // 极少数抢到资格的人进入 MQ 异步落库
				case -1:
					soldOutCount.Add(1)
				case -2:
					dupBuyBlocked.Add(1)
				}
			})
		}
	}

	t0 := time.Now()
	close(start)
	reqWG.Wait()
	close(orderQueue)
	consumerWG.Wait()

	redisStockLeft, _ := rdb.Get(ctx, stockKey).Int()
	redisBuyerCount, _ := rdb.SCard(ctx, buyersKey).Result()

	fmt.Printf("=== 秒杀全链路并发压测（%d 请求抢 %d 件商品，耗时 %v）===\n",
		userCount*clicksPerUser, initStock, time.Since(t0).Round(time.Millisecond))
	fmt.Printf("1. Redis 闸门拦截 | 预扣成功=%d | 已售罄拦截=%d | 一人一单拦截=%d\n",
		preDeductOK.Load(), soldOutCount.Load(), dupBuyBlocked.Load())
	fmt.Printf("2. 模拟异步落库   | 成单=%d | 回补尝试=%d (生效=%d)\n",
		dbOK.Load(), rollbackAttempted.Load(), rollbackApplied.Load())
	fmt.Printf("3. 最终双边对账   | Redis 剩余库存=%d, 买家数=%d | 模拟账本剩余库存=%d, 成单数=%d\n",
		redisStockLeft, redisBuyerCount, ledger.stock, ledger.created)
}
