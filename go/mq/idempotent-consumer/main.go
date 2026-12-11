package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

type PointsEvent struct {
	EventID string `json:"event_id"`
	OrderID int64  `json:"order_id"`
	UserID  int64  `json:"user_id"`
	Points  int64  `json:"points"`
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func isDuplicateKeyErr(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

func setupTables(ctx context.Context, db *sql.DB) error {
	stmts := []string{
		`DROP TABLE IF EXISTS mq_consumed_events`,
		`DROP TABLE IF EXISTS mq_user_points`,
		`DROP TABLE IF EXISTS mq_ship_orders`,
		`CREATE TABLE mq_user_points (
			user_id BIGINT PRIMARY KEY,
			points  BIGINT NOT NULL DEFAULT 0
		) ENGINE=InnoDB`,
		`CREATE TABLE mq_consumed_events (
			event_id    VARCHAR(64) PRIMARY KEY,
			consumed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		) ENGINE=InnoDB`,
		`CREATE TABLE mq_ship_orders (
			order_id BIGINT PRIMARY KEY,
			status   VARCHAR(16) NOT NULL
		) ENGINE=InnoDB`,
		`INSERT INTO mq_user_points (user_id, points) VALUES (1001, 0)`,
		`INSERT INTO mq_ship_orders (order_id, status) VALUES (3001, 'PAID')`,
	}
	for _, s := range stmts {
		if _, err := db.ExecContext(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

func createTopic(ctx context.Context, broker, topic string) error {
	cl, err := kgo.NewClient(kgo.SeedBrokers(broker))
	if err != nil {
		return err
	}
	defer cl.Close()

	req := kmsg.NewPtrCreateTopicsRequest()
	t := kmsg.NewCreateTopicsRequestTopic()
	t.Topic = topic
	t.NumPartitions = 1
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

var (
	errPointsAccountMissing = errors.New("points account not found")
	errShipPreconditionWait = errors.New("order precondition not ready for shipping")
	errShipInvalidState     = errors.New("order in non-shippable terminal state")
)

// ShipOutcome 表示发货状态机条件更新的明确分类结果。
type ShipOutcome int

const (
	ShipSucceeded ShipOutcome = iota
	ShipAlreadyDone
)

// grantPointsIdempotent 方案 1：防重表 UNIQUE/PRIMARY KEY + 加积分在同一个 MySQL 本地事务里
// 返回值 duplicated=true 表示该消息已处理过，调用方应直接 ACK 放行，切勿无限重试
func grantPointsIdempotent(ctx context.Context, db *sql.DB, ev PointsEvent) (duplicated bool, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	// 1. 先插入去重表：同一 event_id 并发到达时，InnoDB 唯一索引只允许 1 个事务插入成功，其余撞 1062
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO mq_consumed_events (event_id) VALUES (?)`, ev.EventID,
	); err != nil {
		if isDuplicateKeyErr(err) {
			return true, nil
		}
		return false, err
	}

	// 2. 在同一个本地事务里加积分，且必须核对 RowsAffected：
	// 若用户积分账户行缺失，绝不能让防重记录单独提交（否则补建账户后重放也会被 1062 跳过，导致永久漏记）。
	res, err := tx.ExecContext(ctx,
		`UPDATE mq_user_points SET points = points + ? WHERE user_id = ?`,
		ev.Points, ev.UserID,
	)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if affected != 1 {
		return false, fmt.Errorf("%w: user_id=%d affected=%d", errPointsAccountMissing, ev.UserID, affected)
	}

	if err := tx.Commit(); err != nil {
		return false, err
	}
	return false, nil
}

// shipOrderStateMachine 方案 2：状态机条件更新（零额外防重表）
// RowsAffected == 0 不能一律当作“已重复发货”直接 ACK，必须回查订单当前状态以区分：
// - 已 SHIPPED：真重复，可安全幂等跳过并 ACK
// - 不存在或仍为 CREATED：前置事件未就绪（乱序），返回错误触发重试/延迟，绝不可误 ACK
// - 已 CLOSED/REFUNDED 等其他状态：非法状态冲突，返回错误告警或转死信人工介入
func shipOrderStateMachine(ctx context.Context, db *sql.DB, orderID int64) (ShipOutcome, error) {
	res, err := db.ExecContext(ctx,
		`UPDATE mq_ship_orders SET status = 'SHIPPED' WHERE order_id = ? AND status = 'PAID'`,
		orderID,
	)
	if err != nil {
		return 0, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if affected == 1 {
		return ShipSucceeded, nil
	}

	var status string
	err = db.QueryRowContext(ctx,
		`SELECT status FROM mq_ship_orders WHERE order_id = ?`, orderID,
	).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: order_id=%d not found", errShipPreconditionWait, orderID)
	}
	if err != nil {
		return 0, err
	}
	switch status {
	case "SHIPPED":
		return ShipAlreadyDone, nil
	case "CREATED":
		return 0, fmt.Errorf("%w: order_id=%d status=%s", errShipPreconditionWait, orderID, status)
	default:
		return 0, fmt.Errorf("%w: order_id=%d status=%s", errShipInvalidState, orderID, status)
	}
}

func main() {
	dsn := envOr("MYSQL_DSN", "root:root@tcp(127.0.0.1:3306)/mq_demo?parseTime=true")
	broker := envOr("KAFKA_BROKERS", "127.0.0.1:9092")
	topic := fmt.Sprintf("demo.idem.paid.%d", time.Now().Unix())

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("open mysql: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(20)

	ctx := context.Background()
	if err := setupTables(ctx, db); err != nil {
		log.Fatalf("setup tables: %v", err)
	}
	defer func() {
		_, _ = db.Exec(`DROP TABLE IF EXISTS mq_consumed_events`)
		_, _ = db.Exec(`DROP TABLE IF EXISTS mq_user_points`)
		_, _ = db.Exec(`DROP TABLE IF EXISTS mq_ship_orders`)
	}()

	if err := createTopic(ctx, broker, topic); err != nil {
		log.Fatalf("create topic: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	// 1. 故意把同一笔订单的同一 event_id 连续发 5 遍进 Kafka（模拟生产重试/Outbox 重发）
	ev := PointsEvent{EventID: "evt-paid-3001", OrderID: 3001, UserID: 1001, Points: 100}
	body, _ := json.Marshal(ev)

	producer, err := kgo.NewClient(kgo.SeedBrokers(broker), kgo.RequiredAcks(kgo.AllISRAcks()))
	if err != nil {
		log.Fatalf("init producer: %v", err)
	}
	defer producer.Close()

	const dupKafkaMsgs = 5
	fmt.Printf("=== 1. 向 Kafka 故意重复发送 %d 条相同事件 (event_id=%s, points=%d) ===\n",
		dupKafkaMsgs, ev.EventID, ev.Points)
	for range dupKafkaMsgs {
		if err := producer.ProduceSync(ctx, &kgo.Record{
			Topic: topic,
			Key:   []byte("order:3001"),
			Value: body,
		}).FirstErr(); err != nil {
			log.Fatalf("produce: %v", err)
		}
	}

	// 2. 消费端手动 ACK 消费这 5 条重复 Kafka 消息，验证方案 1（唯一索引防重表 + 同事务加积分）
	fmt.Println("=== 2. 验证方案 1（MySQL 防重表唯一索引 + 同事务加积分）：Kafka 重复投递 5 次 ===")
	consumer, err := kgo.NewClient(
		kgo.SeedBrokers(broker),
		kgo.ConsumerGroup("group-idem-points"),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(),
	)
	if err != nil {
		log.Fatalf("init consumer: %v", err)
	}
	defer consumer.Close()

	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	seen := 0
	for seen < dupKafkaMsgs {
		fetches := consumer.PollFetches(runCtx)
		if err := fetches.Err(); err != nil {
			log.Fatalf("poll: %v", err)
		}
		fetches.EachRecord(func(r *kgo.Record) {
			var got PointsEvent
			_ = json.Unmarshal(r.Value, &got)
			dup, err := grantPointsIdempotent(runCtx, db, got)
			if err != nil {
				log.Fatalf("grantPoints: %v", err)
			}
			if dup {
				fmt.Printf("  Offset=%d | event=%s 命中防重唯一键(1062) -> 跳过加积分，直接手动 ACK\n", r.Offset, got.EventID)
			} else {
				fmt.Printf("  Offset=%d | event=%s 首次处理成功 -> 积分 +%d，手动 ACK\n", r.Offset, got.EventID, got.Points)
			}
			if err := consumer.CommitRecords(runCtx, r); err != nil {
				log.Printf("  CommitRecords failed: topic=%s P=%d Offset=%d err=%v（可能触发重放，由幂等逻辑兜底）",
					r.Topic, r.Partition, r.Offset, err)
				return
			}
			seen++
		})
	}

	// 3. 进一步加压：10 个并发协程同时冲撞同一条新事件 evt-paid-3002（模拟 Rebalance 双实例并发撞车）
	fmt.Println()
	fmt.Println("=== 3. 并发压测方案 1：10 协程同时争抢同一条 evt-paid-3002 (+100 积分) ===")
	ev2 := PointsEvent{EventID: "evt-paid-3002", OrderID: 3002, UserID: 1001, Points: 100}
	var okCnt, dupCnt atomic.Int64
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			dup, err := grantPointsIdempotent(ctx, db, ev2)
			if err != nil {
				log.Printf("concurrent grant err: %v", err)
				return
			}
			if dup {
				dupCnt.Add(1)
			} else {
				okCnt.Add(1)
			}
		})
	}
	wg.Wait()

	var finalPoints int64
	_ = db.QueryRowContext(ctx, `SELECT points FROM mq_user_points WHERE user_id = 1001`).Scan(&finalPoints)
	fmt.Printf("  结果：首次入账=%d 次，唯一键拦截=%d 次，用户最终积分=%d（预期 200）\n\n",
		okCnt.Load(), dupCnt.Load(), finalPoints)

	// 4. 并发压测方案 2：状态机条件更新（10 协程同时给订单 3001 发货）
	fmt.Println("=== 4. 并发压测方案 2（状态机条件更新）：10 协程同时消费订单 3001 发货事件 ===")
	var shipOK, shipDup atomic.Int64
	for range 10 {
		wg.Go(func() {
			outcome, err := shipOrderStateMachine(ctx, db, 3001)
			if err != nil {
				log.Printf("ship err: %v", err)
				return
			}
			if outcome == ShipAlreadyDone {
				shipDup.Add(1)
			} else {
				shipOK.Add(1)
			}
		})
	}
	wg.Wait()
	fmt.Printf("  结果：真正发货=%d 次，RowsAffected=0 幂等跳过=%d 次\n", shipOK.Load(), shipDup.Load())
}
