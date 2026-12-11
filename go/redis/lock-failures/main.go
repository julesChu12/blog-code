package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// ---------------- 1. 完整可复用的 unlockScript 示例 ----------------

// unlockScript 把“查 token 归属 + 删锁”合并成一次 Redis 原子执行，中间绝不插队。
// KEYS[1]: 锁的 key 名（例如 "lock:refund:10086"）
// ARGV[1]: 当前协程加锁时生成的唯一 token（例如 "token-A"）
// 返回值: 1 表示校验通过且成功删除；0 表示锁已过期或已归属他人，拒绝删除。
var unlockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
else
	return 0
end
`)

func safeUnlock(ctx context.Context, rdb *redis.Client, lockKey, token string) (bool, error) {
	deleted, err := unlockScript.Run(ctx, rdb, []string{lockKey}, token).Int()
	if err != nil {
		return false, err
	}
	return deleted == 1, nil
}

// ---------------- 2. 模拟 MySQL 账本（唯一索引 + 状态机条件更新） ----------------

var errDuplicateRefund = errors.New("mysql Error 1062: Duplicate entry for key 'uk_refund_order_id' / RowsAffected=0")

type OrderLedger struct {
	mu           sync.Mutex
	orderStatus  map[int64]string // 模拟 orders 表 status 字段："PAID" -> "REFUNDED"
	refundedKeys map[int64]bool   // 模拟 order_refunds 表的 UNIQUE KEY uk_refund_order_id(order_id)
	refundTimes  int              // 实际成功退款次数
	totalMoney   int64            // 实际成功退出的总金额
}

func newOrderLedger(orderID int64) *OrderLedger {
	return &OrderLedger{
		orderStatus:  map[int64]string{orderID: "PAID"},
		refundedKeys: make(map[int64]bool),
	}
}

// RefundWithoutGuard：没有 MySQL 唯一索引/状态机校验的脆弱账本（只要双人冲进来就会重复退款）
func (l *OrderLedger) RefundWithoutGuard(orderID int64, amount int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refundTimes++
	l.totalMoney += amount
}

// RefundWithMySQLGuard：生产级 MySQL 最终账本兜底
// 对应真实 MySQL 事务内的两条铁闸：
//  1. UPDATE orders SET status='REFUNDED' WHERE id=? AND status='PAID'  (检查 RowsAffected == 1)
//  2. INSERT INTO order_refunds(order_id, amount) VALUES (?, ?)         (uk_refund_order_id 唯一索引兜底)
func (l *OrderLedger) RefundWithMySQLGuard(orderID int64, amount int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.orderStatus[orderID] != "PAID" || l.refundedKeys[orderID] {
		return errDuplicateRefund
	}
	l.orderStatus[orderID] = "REFUNDED"
	l.refundedKeys[orderID] = true
	l.refundTimes++
	l.totalMoney += amount
	return nil
}

// ---------------- 3. 三个对照实验 ----------------

// 实验 1：解锁拆成 GET + DEL 的竞态误删 vs unlockScript 原子解锁
func demo1GetDelRaceVsUnlockScript(ctx context.Context, rdb *redis.Client) {
	const key = "lock:refund:demo1"
	const ttl = 120 * time.Millisecond
	_ = rdb.Del(ctx, key).Err()

	fmt.Println("=== 实验 1：拆成 GET+DEL 竞态误删 vs unlockScript 原子解锁 ===")

	// --- 反面：A 拆成 GET 和 DEL 两步 ---
	_, _ = rdb.SetNX(ctx, key, "token-A", ttl).Result()
	var wg sync.WaitGroup
	aGotToken := make(chan struct{})
	bAcquired := make(chan struct{})

	wg.Go(func() {
		// 第 1 步：A 查到确实是自己的 token-A
		val, _ := rdb.Get(ctx, key).Result()
		fmt.Printf("  [拆两步] A 执行 GET -> 读到 %q，准备发 DEL...\n", val)
		close(aGotToken)

		// 恰好此时 A 卡顿了几毫秒，期间锁过期被 B 抢走
		<-bAcquired
		if val == "token-A" {
			delN, _ := rdb.Del(ctx, key).Result() // 灾难：把 B 的锁给删了！
			fmt.Printf("  [拆两步] A 发出 DEL -> 删除数量=%d ❌ 把 B 刚拿到的锁误删了！\n", delN)
		}
	})

	wg.Go(func() {
		<-aGotToken
		time.Sleep(150 * time.Millisecond) // 等 A 的锁过期
		ok, _ := rdb.SetNX(ctx, key, "token-B", time.Second).Result()
		fmt.Printf("  [拆两步] A 锁已过期，B 抢到新锁(token-B): %v\n", ok)
		close(bAcquired)
	})
	wg.Wait()

	// --- 正面：A 改用 unlockScript ---
	_ = rdb.Del(ctx, key).Err()
	_, _ = rdb.SetNX(ctx, key, "token-A", ttl).Result()
	time.Sleep(150 * time.Millisecond) // A 锁过期
	_, _ = rdb.SetNX(ctx, key, "token-B", time.Second).Result()
	deleted, err := safeUnlock(ctx, rdb, key, "token-A")
	curOwner, _ := rdb.Get(ctx, key).Result()
	fmt.Printf("  [Lua解]  A 调 unlockScript(token-A) -> deleted=%v err=%v | 锁当前归属=%q ✅ B 的锁完好无损！\n\n",
		deleted, err, curOwner)
	_ = rdb.Del(ctx, key).Err()
}

// 实验 2：故障 A —— Redis 主从异步复制切主丢锁，MySQL 账本兜底防重
func demo2MasterFailoverLostLock(ctx context.Context, rdb *redis.Client) {
	const (
		orderID      = int64(10086)
		refundAmt    = int64(100)
		oldMasterKey = "lock:old_master:refund:10086"
		newMasterKey = "lock:new_master:refund:10086" // 模拟刚被哨兵提升、尚未同步到锁的新主库
	)
	_ = rdb.Del(ctx, oldMasterKey, newMasterKey).Err()

	fmt.Println("=== 实验 2：故障 A（Redis 主从异步切主丢锁 -> 两人同时持锁退款） ===")

	badLedger := newOrderLedger(orderID)
	goodLedger := newOrderLedger(orderID)

	var wg sync.WaitGroup
	failoverDone := make(chan struct{})

	// 协程 A：在旧主库拿到锁
	wg.Go(func() {
		ok, _ := rdb.SetNX(ctx, oldMasterKey, "token-A", 5*time.Second).Result()
		fmt.Printf("  t1 | 协程 A 在【旧主库】加锁成功: %v\n", ok)
		<-failoverDone // 模拟主从切换瞬间，A 毫不知情继续去执行退款

		badLedger.RefundWithoutGuard(orderID, refundAmt)
		if err := goodLedger.RefundWithMySQLGuard(orderID, refundAmt); err != nil {
			fmt.Printf("  t4 | 协程 A 退款被 MySQL 账本拦截: %v\n", err)
		} else {
			fmt.Println("  t4 | 协程 A 在 MySQL 账本退款成功 (100元)")
		}
	})

	// 协程 B：旧主宕机未同步锁，哨兵切到新主库 -> B 在新主库也抢到锁！
	wg.Go(func() {
		time.Sleep(30 * time.Millisecond)
		ok, _ := rdb.SetNX(ctx, newMasterKey, "token-B", 5*time.Second).Result()
		fmt.Printf("  t2 | 旧主宕机未同步锁 -> 协程 B 在【新主库】加锁也成功: %v（双人同时持锁！）\n", ok)
		close(failoverDone)

		badLedger.RefundWithoutGuard(orderID, refundAmt)
		if err := goodLedger.RefundWithMySQLGuard(orderID, refundAmt); err != nil {
			fmt.Printf("  t3 | 协程 B 退款被 MySQL 账本拦截: %v\n", err)
		} else {
			fmt.Println("  t3 | 协程 B 在 MySQL 账本退款成功 (100元)")
		}
	})
	wg.Wait()

	fmt.Printf("  --> 无 MySQL 兜底结果: 退款 %d 次，总金额=%d元 ❌ 重复退款事故！\n", badLedger.refundTimes, badLedger.totalMoney)
	fmt.Printf("  --> 有 MySQL 兜底结果: 退款 %d 次，总金额=%d元 ✅ 最终账本绝对正确！\n\n", goodLedger.refundTimes, goodLedger.totalMoney)
	_ = rdb.Del(ctx, oldMasterKey, newMasterKey).Err()
}

// 实验 3：故障 B —— Go 客户端进程卡顿 / GC STW 超出 TTL，苏醒后发出迟到退款
func demo3ClientSTWDelay(ctx context.Context, rdb *redis.Client) {
	const (
		orderID   = int64(20088)
		refundAmt = int64(100)
		lockKey   = "lock:refund:20088"
		ttl       = 150 * time.Millisecond
	)
	_ = rdb.Del(ctx, lockKey).Err()

	fmt.Println("=== 实验 3：故障 B（客户端进程 STW 卡顿 250ms 超出 TTL=150ms -> 苏醒后迟到写入） ===")

	badLedger := newOrderLedger(orderID)
	goodLedger := newOrderLedger(orderID)

	var wg sync.WaitGroup
	aLocked := make(chan struct{})

	// 协程 A：正常拿到锁，拼好退款请求后遭遇 250ms 长时间停顿（模拟 GC STW / CPU 饿死）
	wg.Go(func() {
		ok, _ := rdb.SetNX(ctx, lockKey, "token-A", ttl).Result()
		fmt.Printf("  t=  0ms | 协程 A 加锁成功(TTL=150ms): %v，正准备退款却遭遇 STW 卡顿 250ms...\n", ok)
		close(aLocked)

		time.Sleep(250 * time.Millisecond) // 进程冻住：看门狗也一起冻住，第 150ms 锁过期！

		fmt.Println("  t=250ms | 协程 A 从 STW 苏醒，浑然不知锁已过期，把准备好的退款发向账本...")
		badLedger.RefundWithoutGuard(orderID, refundAmt)
		if err := goodLedger.RefundWithMySQLGuard(orderID, refundAmt); err != nil {
			fmt.Printf("  t=250ms | ✅ MySQL 账本拦截了 A 的迟到退款: %v\n", err)
		}
		_, _ = safeUnlock(ctx, rdb, lockKey, "token-A")
	})

	// 协程 B：第 180ms 锁已自动过期，B 合法拿到锁完成退款并安全解锁
	wg.Go(func() {
		<-aLocked
		time.Sleep(180 * time.Millisecond)
		ok, _ := rdb.SetNX(ctx, lockKey, "token-B", ttl).Result()
		fmt.Printf("  t=180ms | A 的锁已过期，协程 B 合法拿到锁: %v -> 完成退款 100 元并安全解锁\n", ok)
		badLedger.RefundWithoutGuard(orderID, refundAmt)
		_ = goodLedger.RefundWithMySQLGuard(orderID, refundAmt)
		_, _ = safeUnlock(ctx, rdb, lockKey, "token-B")
	})
	wg.Wait()

	fmt.Printf("  --> 无 MySQL 兜底结果: 退款 %d 次，总金额=%d元 ❌ 连 Redlock 都防不住的重复退款！\n", badLedger.refundTimes, badLedger.totalMoney)
	fmt.Printf("  --> 有 MySQL 兜底结果: 退款 %d 次，总金额=%d元 ✅ 账本唯一索引 + 状态机死守底线！\n", goodLedger.refundTimes, goodLedger.totalMoney)
}

func main() {
	rdb := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:6379",
		DB:           9,
		DialTimeout:  500 * time.Millisecond,
		ReadTimeout:  200 * time.Millisecond,
		WriteTimeout: 200 * time.Millisecond,
		MaxRetries:   -1, // -1 禁用自动重试（0 会触发默认 3 次）
		PoolSize:     32,
	})
	defer func() {
		_ = rdb.Del(context.Background(),
			"lock:refund:demo1",
			"lock:old_master:refund:10086",
			"lock:new_master:refund:10086",
			"lock:refund:20088",
		).Err()
		_ = rdb.Close()
	}()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("连接 Redis 失败: %v", err)
	}

	demo1GetDelRaceVsUnlockScript(ctx, rdb)
	demo2MasterFailoverLostLock(ctx, rdb)
	demo3ClientSTWDelay(ctx, rdb)
}
