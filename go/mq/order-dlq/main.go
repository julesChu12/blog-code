package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

type OrderLifecycleEvent struct {
	OrderID int64  `json:"order_id"`
	Step    string `json:"step"` // CREATED -> PAID -> SHIPPED
}

// 异常分类：区分「瞬态可重试错误」与「永久毒丸错误」
var (
	errTransient = errors.New("transient downstream timeout")
	errPoison    = errors.New("permanent malformed payload")
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func createTopics(ctx context.Context, broker string, specs map[string]int32) error {
	cl, err := kgo.NewClient(kgo.SeedBrokers(broker))
	if err != nil {
		return err
	}
	defer cl.Close()

	req := kmsg.NewPtrCreateTopicsRequest()
	for name, parts := range specs {
		t := kmsg.NewCreateTopicsRequestTopic()
		t.Topic = name
		t.NumPartitions = parts
		t.ReplicationFactor = 1
		req.Topics = append(req.Topics, t)
	}
	resp, err := req.RequestWith(ctx, cl)
	if err != nil {
		return err
	}
	for _, t := range resp.Topics {
		if t.ErrorCode != 0 && t.ErrorCode != 36 {
			return fmt.Errorf("create topic %s code=%d", t.Topic, t.ErrorCode)
		}
	}
	return nil
}

// sendToDLQ 把超过重试上限或永久格式错误的毒丸消息转发到死信队列，并附带排障元数据 Header
func sendToDLQ(ctx context.Context, producer *kgo.Client, dlqTopic string, orig *kgo.Record, reason error) error {
	dlqRec := &kgo.Record{
		Topic: dlqTopic,
		Key:   orig.Key,
		Value: orig.Value,
		Headers: []kgo.RecordHeader{
			{Key: "dlq_reason", Value: []byte(reason.Error())},
			{Key: "orig_topic", Value: []byte(orig.Topic)},
			{Key: "orig_partition", Value: fmt.Appendf(nil, "%d", orig.Partition)},
			{Key: "orig_offset", Value: fmt.Appendf(nil, "%d", orig.Offset)},
		},
	}
	return producer.ProduceSync(ctx, dlqRec).FirstErr()
}

func main() {
	broker := envOr("KAFKA_BROKERS", "127.0.0.1:9092")
	ts := time.Now().Unix()
	mainTopic := fmt.Sprintf("demo.order.lifecycle.%d", ts)
	dlqTopic := fmt.Sprintf("demo.order.dlq.%d", ts)

	ctx := context.Background()
	if err := createTopics(ctx, broker, map[string]int32{
		mainTopic: 3,
		dlqTopic:  1,
	}); err != nil {
		log.Fatalf("create topics: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	producer, err := kgo.NewClient(
		kgo.SeedBrokers(broker),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		// 默认开启发送幂等 + 按 Key 哈希分区：同一 order_id 严格进入同一 Partition 且重试不插队
	)
	if err != nil {
		log.Fatalf("init producer: %v", err)
	}
	defer producer.Close()

	// 1. 发送 8 条消息：
	//    - order:6001 (CREATED -> PAID -> SHIPPED) 局部有序
	//    - order:6002 (CREATED -> PAID -> SHIPPED) 局部有序
	//    - order:9999 故意塞进一条非法 JSON 毒丸消息（夹在正常消息中间，测试会不会堵死后面订单）
	//    - order:6003 模拟下游 MySQL 瞬态超时 2 次后恢复
	fmt.Println("=== 1. 按 order_id 作为 Key 发送消息（含 1 条毒丸 + 1 条瞬态超时）===")
	type rawMsg struct {
		key   string
		value string
	}
	inputs := []rawMsg{
		{"order:6001", `{"order_id":6001,"step":"CREATED"}`},
		{"order:9999", `{broken-json-poison-pill`},
		{"order:6002", `{"order_id":6002,"step":"CREATED"}`},
		{"order:6001", `{"order_id":6001,"step":"PAID"}`},
		{"order:6003", `{"order_id":6003,"step":"CREATED"}`},
		{"order:6002", `{"order_id":6002,"step":"PAID"}`},
		{"order:6001", `{"order_id":6001,"step":"SHIPPED"}`},
		{"order:6002", `{"order_id":6002,"step":"SHIPPED"}`},
	}

	for _, in := range inputs {
		rec := &kgo.Record{Topic: mainTopic, Key: []byte(in.key), Value: []byte(in.value)}
		if err := producer.ProduceSync(ctx, rec).FirstErr(); err != nil {
			log.Fatalf("produce: %v", err)
		}
		fmt.Printf("  发送 | key=%-10s -> Partition=%d Offset=%d payload=%s\n",
			in.key, rec.Partition, rec.Offset, in.value)
	}
	fmt.Println()

	// 2. 消费主队列：验证局部保序 + 瞬态退避重试 + 毒丸直发 DLQ 不卡队头
	fmt.Println("=== 2. 消费主 Topic（局部保序 + 异常分类：瞬态退避重试 / 毒丸直发 DLQ）===")
	consumer, err := kgo.NewClient(
		kgo.SeedBrokers(broker),
		kgo.ConsumerGroup("group-order-lifecycle"),
		kgo.ConsumeTopics(mainTopic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(),
	)
	if err != nil {
		log.Fatalf("init consumer: %v", err)
	}
	defer consumer.Close()

	var transientFailsLeft atomic.Int32
	transientFailsLeft.Store(2) // order:6003 前 2 次模拟瞬态超时，第 3 次成功

	processOne := func(r *kgo.Record) error {
		var ev OrderLifecycleEvent
		if err := json.Unmarshal(r.Value, &ev); err != nil {
			return fmt.Errorf("%w: %v", errPoison, err)
		}
		if ev.OrderID == 6003 && transientFailsLeft.Add(-1) >= 0 {
			return fmt.Errorf("%w: db busy for order 6003", errTransient)
		}
		fmt.Printf("  [消费成功] P=%d Offset=%d | order=%d step=%s\n", r.Partition, r.Offset, ev.OrderID, ev.Step)
		return nil
	}

	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	const maxRetries = 3
	handled := 0

	for handled < len(inputs) {
		fetches := consumer.PollFetches(runCtx)
		if err := fetches.Err(); err != nil {
			log.Fatalf("poll main: %v", err)
		}
		fetches.EachRecord(func(r *kgo.Record) {
			var lastErr error
			for attempt := 1; attempt <= maxRetries; attempt++ {
				lastErr = processOne(r)
				if lastErr == nil {
					break
				}
				// 永久性错误（JSON 解析失败/字段非法）：重试一万次也没用，立刻跳出送 DLQ！
				if errors.Is(lastErr, errPoison) {
					fmt.Printf("  [识别毒丸] P=%d Offset=%d key=%s 永久不可恢复错误，跳过重试直发 DLQ\n",
						r.Partition, r.Offset, string(r.Key))
					break
				}
				// 瞬态错误（网络/DB 抖动）：指数退避重试
				backoff := time.Duration(attempt*50) * time.Millisecond
				fmt.Printf("  [瞬态重试] P=%d Offset=%d key=%s 第 %d 次失败(%v)，退避 %v 后重试...\n",
					r.Partition, r.Offset, string(r.Key), attempt, lastErr, backoff)
				time.Sleep(backoff)
			}

			if lastErr != nil {
				if err := sendToDLQ(runCtx, producer, dlqTopic, r, lastErr); err != nil {
					log.Fatalf("send dlq: %v", err)
				}
			}
			// 无论成功还是已安全转存 DLQ，均手动提交 Offset，绝不让单条毒丸堵死整条分区！
			if err := consumer.CommitRecords(runCtx, r); err != nil {
				log.Fatalf("commit: %v", err)
			}
			handled++
		})
	}
	fmt.Println()

	// 3. 读取死信队列，核对毒丸消息与排障上下文是否完整落盘
	fmt.Println("=== 3. 检查死信队列（DLQ）留存记录，供告警与人工排障重放 ===")
	dlqConsumer, err := kgo.NewClient(
		kgo.SeedBrokers(broker),
		kgo.ConsumerGroup("group-dlq-inspector"),
		kgo.ConsumeTopics(dlqTopic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
	)
	if err != nil {
		log.Fatalf("init dlq consumer: %v", err)
	}
	defer dlqConsumer.Close()

	dlqCtx, dlqCancel := context.WithTimeout(ctx, 5*time.Second)
	defer dlqCancel()
	fetches := dlqConsumer.PollFetches(dlqCtx)
	fetches.EachRecord(func(r *kgo.Record) {
		hdrs := make(map[string]string, len(r.Headers))
		for _, h := range r.Headers {
			hdrs[h.Key] = string(h.Value)
		}
		fmt.Printf("  [DLQ 收到] key=%s orig=%s[P=%s,Offset=%s] reason=%s payload=%s\n",
			string(r.Key), hdrs["orig_topic"], hdrs["orig_partition"], hdrs["orig_offset"],
			hdrs["dlq_reason"], string(r.Value))
	})
}
