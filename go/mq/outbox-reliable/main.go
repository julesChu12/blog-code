package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

type OrderPaidEvent struct {
	EventID string `json:"event_id"`
	OrderID int64  `json:"order_id"`
	Amount  int64  `json:"amount"`
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func setupTables(ctx context.Context, db *sql.DB) error {
	stmts := []string{
		`DROP TABLE IF EXISTS mq_outbox_events`,
		`DROP TABLE IF EXISTS mq_orders`,
		`CREATE TABLE mq_orders (
			order_id BIGINT PRIMARY KEY,
			amount   BIGINT NOT NULL,
			status   VARCHAR(16) NOT NULL,
			paid_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		) ENGINE=InnoDB`,
		`CREATE TABLE mq_outbox_events (
			id         BIGINT AUTO_INCREMENT PRIMARY KEY,
			event_id   VARCHAR(64) NOT NULL UNIQUE,
			topic      VARCHAR(128) NOT NULL,
			msg_key    VARCHAR(64) NOT NULL,
			payload    TEXT NOT NULL,
			status     VARCHAR(16) NOT NULL DEFAULT 'PENDING',
			retry_cnt  INT NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			INDEX idx_status_id (status, id)
		) ENGINE=InnoDB`,
	}
	for _, s := range stmts {
		if _, err := db.ExecContext(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

func createTopic(ctx context.Context, broker, topic string, partitions int32) error {
	cl, err := kgo.NewClient(kgo.SeedBrokers(broker))
	if err != nil {
		return err
	}
	defer cl.Close()

	req := kmsg.NewPtrCreateTopicsRequest()
	t := kmsg.NewCreateTopicsRequestTopic()
	t.Topic = topic
	t.NumPartitions = partitions
	t.ReplicationFactor = 1
	req.Topics = append(req.Topics, t)

	resp, err := req.RequestWith(ctx, cl)
	if err != nil {
		return err
	}
	if len(resp.Topics) > 0 && resp.Topics[0].ErrorCode != 0 && resp.Topics[0].ErrorCode != 36 {
		return fmt.Errorf("create topic code=%d", resp.Topics[0].ErrorCode)
	}
	return nil
}

// payOrderAtomic 核心：订单状态变更 + 本地消息表记录放在同一个 MySQL 本地事务里，要么同成，要么同滚
func payOrderAtomic(ctx context.Context, db *sql.DB, topic string, orderID, amount int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO mq_orders (order_id, amount, status) VALUES (?, ?, 'PAID')`,
		orderID, amount,
	); err != nil {
		return err
	}

	ev := OrderPaidEvent{
		EventID: fmt.Sprintf("evt-paid-%d", orderID),
		OrderID: orderID,
		Amount:  amount,
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO mq_outbox_events (event_id, topic, msg_key, payload, status) VALUES (?, ?, ?, ?, 'PENDING')`,
		ev.EventID, topic, fmt.Sprintf("order:%d", orderID), string(body),
	); err != nil {
		return err
	}

	return tx.Commit()
}

// relayOutboxBatch 后台中继 Worker：捞 PENDING 事件 -> 同步发 Kafka (acks=all) -> 标记 SENT
// simulateFailOnce 用于模拟第一次发 Kafka 网络闪断，验证 Outbox 自动重试不丢消息
func relayOutboxBatch(ctx context.Context, db *sql.DB, producer *kgo.Client, simulateFailOnce *atomic.Bool) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	// FOR UPDATE SKIP LOCKED：支持多实例中继 Worker 并行捞取，互不抢重同一批行
	rows, err := tx.QueryContext(ctx, `
		SELECT id, event_id, topic, msg_key, payload
		FROM mq_outbox_events
		WHERE status = 'PENDING'
		ORDER BY id ASC
		LIMIT 10
		FOR UPDATE SKIP LOCKED
	`)
	if err != nil {
		return 0, err
	}

	type outboxRow struct {
		id      int64
		eventID string
		topic   string
		key     string
		payload string
	}
	var batch []outboxRow
	for rows.Next() {
		var r outboxRow
		if err := rows.Scan(&r.id, &r.eventID, &r.topic, &r.key, &r.payload); err != nil {
			rows.Close()
			return 0, err
		}
		batch = append(batch, r)
	}
	rows.Close()
	if len(batch) == 0 {
		return 0, tx.Commit()
	}

	sent := 0
	for _, r := range batch {
		// 故意让第一条事件在第一次投递时模拟网络超时，观察下一轮捞取自动补发
		if simulateFailOnce.CompareAndSwap(true, false) {
			if _, err := tx.ExecContext(ctx,
				`UPDATE mq_outbox_events SET retry_cnt = retry_cnt + 1 WHERE id = ?`, r.id,
			); err != nil {
				return sent, err
			}
			fmt.Printf("  [Relay 模拟故障] event=%s 首次发 Kafka 网络超时 -> 保持 PENDING 等下一轮重试\n", r.eventID)
			continue
		}

		rec := &kgo.Record{
			Topic: r.topic,
			Key:   []byte(r.key),
			Value: []byte(r.payload),
		}
		// 同步发送 + RequiredAcks(AllISRAcks) 确保 Broker 真正落稳再改本地表状态
		if err := producer.ProduceSync(ctx, rec).FirstErr(); err != nil {
			_, _ = tx.ExecContext(ctx, `UPDATE mq_outbox_events SET retry_cnt = retry_cnt + 1 WHERE id = ?`, r.id)
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE mq_outbox_events SET status = 'SENT' WHERE id = ?`, r.id,
		); err != nil {
			return sent, err
		}
		fmt.Printf("  [Relay 投递成功] event=%s -> Partition=%d Offset=%d -> Outbox 标记 SENT\n",
			r.eventID, rec.Partition, rec.Offset)
		sent++
	}

	return sent, tx.Commit()
}

// consumeWithManualACK 消费端严格关闭自动提交：先完成业务处理，再手动 CommitRecords (ACK)
func consumeWithManualACK(ctx context.Context, broker, topic, group string, expected int) error {
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(broker),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(), // 关键：禁用自动提交 Offset！
	)
	if err != nil {
		return err
	}
	defer cl.Close()

	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	handled := 0
	for handled < expected {
		fetches := cl.PollFetches(runCtx)
		if err := fetches.Err(); err != nil {
			return err
		}
		var commitErr error
		fetches.EachRecord(func(r *kgo.Record) {
			var ev OrderPaidEvent
			if err := json.Unmarshal(r.Value, &ev); err != nil {
				commitErr = err
				return
			}
			// 1. 先同步完成下游业务处理（此处打印代表落库成功）
			fmt.Printf("  [Consumer 处理完成] order=%d amount=%d (P=%d Offset=%d) -> 手动 ACK\n",
				ev.OrderID, ev.Amount, r.Partition, r.Offset)
			// 2. 业务确认成功后，才手动提交该条消息的 Offset
			if err := cl.CommitRecords(runCtx, r); err != nil {
				commitErr = err
				return
			}
			handled++
		})
		if commitErr != nil {
			return commitErr
		}
	}
	return nil
}

func main() {
	dsn := envOr("MYSQL_DSN", "root:root@tcp(127.0.0.1:3306)/mq_demo?parseTime=true")
	broker := envOr("KAFKA_BROKERS", "127.0.0.1:9092")
	topic := fmt.Sprintf("demo.outbox.paid.%d", time.Now().Unix())

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("open mysql: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	if err := setupTables(ctx, db); err != nil {
		log.Fatalf("setup tables: %v", err)
	}
	defer func() {
		_, _ = db.Exec(`DROP TABLE IF EXISTS mq_outbox_events`)
		_, _ = db.Exec(`DROP TABLE IF EXISTS mq_orders`)
	}()

	if err := createTopic(ctx, broker, topic, 3); err != nil {
		log.Fatalf("create topic: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	// 1. 并发模拟 6 笔订单同时支付：每笔订单 + Outbox 消息在同一个 MySQL 本地事务内原子提交
	const orderCount = 6
	fmt.Printf("=== 1. 并发支付 %d 笔订单（订单表 + 本地消息表同事务原子提交）===\n", orderCount)
	var payWG sync.WaitGroup
	for i := range orderCount {
		orderID := int64(2001 + i)
		payWG.Go(func() {
			if err := payOrderAtomic(ctx, db, topic, orderID, 9900); err != nil {
				log.Printf("payOrder %d err: %v", orderID, err)
			}
		})
	}
	payWG.Wait()

	var pendingCnt int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mq_outbox_events WHERE status='PENDING'`).Scan(&pendingCnt)
	fmt.Printf("  MySQL 事务提交完成：orders=%d, outbox PENDING=%d\n\n", orderCount, pendingCnt)

	// 2. 启动 Outbox Relay：配置 acks=all（RequiredAcks AllISRAcks），并故意注入一次发送超时
	fmt.Println("=== 2. Outbox Relay 轮询补发（acks=all，含首次超时重试验证）===")
	producer, err := kgo.NewClient(
		kgo.SeedBrokers(broker),
		kgo.RequiredAcks(kgo.AllISRAcks()), // 等价 acks=all
	)
	if err != nil {
		log.Fatalf("init producer: %v", err)
	}
	defer producer.Close()

	var failFirst atomic.Bool
	failFirst.Store(true)

	totalSent := 0
	for round := 1; totalSent < orderCount; round++ {
		fmt.Printf("  -- Relay 第 %d 轮扫表 --\n", round)
		n, err := relayOutboxBatch(ctx, db, producer, &failFirst)
		if err != nil {
			log.Fatalf("relay round %d err: %v", round, err)
		}
		totalSent += n
	}

	var sentCnt, leftPending int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mq_outbox_events WHERE status='SENT'`).Scan(&sentCnt)
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mq_outbox_events WHERE status='PENDING'`).Scan(&leftPending)
	fmt.Printf("  Relay 完成：SENT=%d, PENDING=%d（0 丢失）\n\n", sentCnt, leftPending)

	// 3. 消费端手动 ACK 验证
	fmt.Println("=== 3. 消费端禁用自动提交，先处理业务再手动 CommitRecords (ACK) ===")
	if err := consumeWithManualACK(ctx, broker, topic, "group-outbox-points", orderCount); err != nil {
		log.Fatalf("consume err: %v", err)
	}
	fmt.Printf("  全部 %d 笔订单端到端不丢送达并手动 ACK 完成！\n", orderCount)
}
