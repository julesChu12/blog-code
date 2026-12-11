package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

const brokerAddr = "127.0.0.1:9092"

// createTopicWithPartitions 使用 Kafka 原生协议创建指定分区数的测试 Topic
func createTopicWithPartitions(ctx context.Context, topic string, partitions int32) error {
	cl, err := kgo.NewClient(kgo.SeedBrokers(brokerAddr))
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
	if len(resp.Topics) > 0 && resp.Topics[0].ErrorCode != 0 && resp.Topics[0].ErrorCode != 36 { // 36 = TOPIC_ALREADY_EXISTS
		return fmt.Errorf("create topic err code=%d msg=%v", resp.Topics[0].ErrorCode, resp.Topics[0].ErrorMessage)
	}
	return nil
}

// produceOrders 发送 n 条订单支付消息，轮询均匀打散到 3 个分区
func produceOrders(ctx context.Context, topic string, n int) error {
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(brokerAddr),
		kgo.RecordPartitioner(kgo.ManualPartitioner()), // 明确指定分区，方便直观观察 3 分区分布
	)
	if err != nil {
		return err
	}
	defer cl.Close()

	fmt.Printf("=== 1. 向 3 分区 Topic (%s) 发送 %d 条 order.paid 消息 ===\n", topic, n)
	for i := range n {
		rec := &kgo.Record{
			Topic:     topic,
			Partition: int32(i % 3), // 均匀落到 P0 / P1 / P2
			Key:       fmt.Appendf(nil, "order:%d", 1001+i),
			Value:     fmt.Appendf(nil, `{"order_id":%d,"amount":9900}`, 1001+i),
		}
		res := cl.ProduceSync(ctx, rec)
		if err := res.FirstErr(); err != nil {
			return err
		}
		fmt.Printf("  发送成功 | key=%-10s -> Partition=%d Offset=%d\n", string(rec.Key), rec.Partition, rec.Offset)
	}
	fmt.Println()
	return nil
}

// consumeGroup 启动指定数量的消费者协程同属一个 Consumer Group，直到读够 target 条或超时
func consumeGroup(ctx context.Context, topic, group string, consumerNum int, target int64) {
	var total atomic.Int64
	counts := make([]atomic.Int64, consumerNum)
	partSets := make([]map[int32]bool, consumerNum)
	var mu sync.Mutex

	runCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	for i := range consumerNum {
		idx := i
		partSets[idx] = make(map[int32]bool)
		wg.Go(func() {
			cl, err := kgo.NewClient(
				kgo.SeedBrokers(brokerAddr),
				kgo.ConsumerGroup(group),
				kgo.ConsumeTopics(topic),
				kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
			)
			if err != nil {
				log.Printf("group=%s consumer#%d init err: %v", group, idx, err)
				return
			}
			defer cl.Close()

			for {
				fetches := cl.PollFetches(runCtx)
				if runCtx.Err() != nil {
					return
				}
				fetches.EachRecord(func(r *kgo.Record) {
					counts[idx].Add(1)
					mu.Lock()
					partSets[idx][r.Partition] = true
					mu.Unlock()
					if total.Add(1) >= target {
						cancel() // 收齐目标条数后通知同组所有消费者优雅退出
					}
				})
			}
		})
	}
	wg.Wait()

	fmt.Printf("  ConsumerGroup=%-14s (%d 个消费者实例) -> 合计收到 %d/%d 条:\n",
		group, consumerNum, total.Load(), target)
	for i := range consumerNum {
		parts := make([]int32, 0, len(partSets[i]))
		for p := range partSets[i] {
			parts = append(parts, p)
		}
		idleTag := ""
		if counts[i].Load() == 0 {
			idleTag = " <-- 闲置！分区不够分了"
		}
		fmt.Printf("    消费者 #%d: 负责分区=%v 收到=%d 条%s\n", i+1, parts, counts[i].Load(), idleTag)
	}
}

func main() {
	ctx := context.Background()
	topic := fmt.Sprintf("demo.order.paid.%d", time.Now().Unix())
	const msgCount = 9

	if err := createTopicWithPartitions(ctx, topic, 3); err != nil {
		log.Fatalf("创建 Topic 失败（请确认 kafka-learn 9092 已启动）: %v", err)
	}
	// 等元数据生效
	time.Sleep(300 * time.Millisecond)

	if err := produceOrders(ctx, topic, msgCount); err != nil {
		log.Fatalf("发送失败: %v", err)
	}

	// 验证规矩 1：不同 Consumer Group 各自独立收全量（广播解耦）
	fmt.Println("=== 2. 验证广播解耦：积分组 & 物流组各自消费完整一份 ===")
	var broadcastWG sync.WaitGroup
	broadcastWG.Go(func() {
		consumeGroup(ctx, topic, "group-points", 2, msgCount)
	})
	broadcastWG.Go(func() {
		consumeGroup(ctx, topic, "group-ship", 1, msgCount)
	})
	broadcastWG.Wait()
	fmt.Println()

	// 验证规矩 2：同组内 4 个消费者抢 3 个分区 -> 必然有 1 个彻底闲着！
	fmt.Println("=== 3. 验证分区上限：同组启动 4 个消费者抢 3 个分区 ===")
	consumeGroup(ctx, topic, "group-over-scale", 4, msgCount)
}
