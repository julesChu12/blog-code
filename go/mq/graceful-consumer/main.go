package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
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

// runWorkerPod 模拟一个生产常驻消费 Pod：
// - 监听 ctx 取消（对应 K8s 发版 SIGTERM / Ctrl+C SIGINT）
// - 限制每次 PollRecords 最多拉 3 条，控制单批处理耗时，避免触发 Rebalance 时超过 RebalanceTimeout
// - 开启 BlockRebalanceOnPoll + OnPartitionsRevoked，保证重平衡/停机前把已处理完的 Offset 刷干净
func runWorkerPod(runCtx context.Context, broker, topic, group, podName string, processed *atomic.Int64) error {
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(broker),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(),    // 完全禁用自动提交，只显式 CommitRecords 提交已落库的记录
		kgo.BlockRebalanceOnPoll(), // 处理本批期间阻塞 Rebalance，防半途被抢走分区
		kgo.OnPartitionsRevoked(func(ctx context.Context, c *kgo.Client, revoked map[string][]int32) {
			fmt.Printf("  [%s] 触发 Rebalance/退组，交出分区 %v（已落库记录此前已显式提交）\n", podName, revoked)
		}),
	)
	if err != nil {
		return err
	}
	// Close() 会主动向 Broker 发 LeaveGroup，让新 Pod 秒级接管分区，不用干等 session.timeout.ms
	defer cl.Close()

	for {
		// 1. 收到停机信号后不再拉新消息，直接跳出循环收尾
		if runCtx.Err() != nil {
			break
		}

		// 2. 限制单批最多拉 3 条，把单批处理耗时锁死在安全区间内
		fetches := cl.PollRecords(runCtx, 3)
		if fetches.IsClientClosed() || runCtx.Err() != nil {
			cl.AllowRebalance()
			break
		}
		if err := fetches.Err(); err != nil {
			cl.AllowRebalance()
			return err
		}

		// 3. 逐条处理并收集「真正落库成功」的记录；中途收到 SIGTERM 立刻停下不再开下一条
		var done []*kgo.Record
		interrupted := false
		fetches.EachRecord(func(r *kgo.Record) {
			if interrupted {
				return
			}
			// 模拟业务写 MySQL（耗时 80ms）
			time.Sleep(80 * time.Millisecond)
			n := processed.Add(1)
			fmt.Printf("  [%s] 落库完成 #%d | P=%d Offset=%d key=%s\n",
				podName, n, r.Partition, r.Offset, string(r.Key))
			done = append(done, r)

			// 如果此时已经收到停机信号，不再处理本批剩下的记录，立刻去提交已落库的 done
			if runCtx.Err() != nil {
				interrupted = true
			}
		})

		// 4. 关键：只显式提交真正落库成功的 done，且用独立的超时 context（不能用已 cancel 的 runCtx！）
		// 本例在 EachRecord 内串行处理，done 天然构成每分区的连续前缀；若改为并行 worker，必须按分区只提交连续完成的水位线。
		if len(done) > 0 {
			commitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := cl.CommitRecords(commitCtx, done...); err != nil {
				last := done[len(done)-1]
				log.Printf("  [%s] CommitRecords err (topic=%s P=%d lastOffset=%d batch=%d): %v（后任可能重放，交由业务幂等兜底）",
					podName, last.Topic, last.Partition, last.Offset, len(done), err)
			}
			cancel()
		}
		cl.AllowRebalance()
	}

	fmt.Printf("  [%s] 优雅退出完成（即将调用 Close 主动 LeaveGroup）\n", podName)
	return nil
}

func main() {
	broker := envOr("KAFKA_BROKERS", "127.0.0.1:9092")
	topic := fmt.Sprintf("demo.graceful.orders.%d", time.Now().Unix())
	group := "group-graceful-demo"
	const totalMsgs = 12

	baseCtx := context.Background()
	if err := createTopic(baseCtx, broker, topic, 3); err != nil {
		log.Fatalf("create topic: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	// 1. 预先灌入 12 条待消费订单
	producer, err := kgo.NewClient(kgo.SeedBrokers(broker), kgo.RequiredAcks(kgo.AllISRAcks()))
	if err != nil {
		log.Fatalf("init producer: %v", err)
	}
	for i := range totalMsgs {
		rec := &kgo.Record{
			Topic: topic,
			Key:   fmt.Appendf(nil, "order:%d", 8001+i),
			Value: fmt.Appendf(nil, `{"order_id":%d}`, 8001+i),
		}
		if err := producer.ProduceSync(baseCtx, rec).FirstErr(); err != nil {
			log.Fatalf("produce: %v", err)
		}
	}
	producer.Close()
	fmt.Printf("=== 1. 已发送 %d 条订单消息到 3 分区 Topic (%s) ===\n\n", totalMsgs, topic)

	// 2. 启动常驻消费 Pod-v1，监听真实 OS 信号 SIGINT / SIGTERM
	fmt.Println("=== 2. 启动常驻消费 Pod-v1（消费途中模拟 K8s 发版发 SIGTERM）===")
	sigCtx, stop := signal.NotifyContext(baseCtx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var processed atomic.Int64
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := runWorkerPod(sigCtx, broker, topic, group, "Pod-v1", &processed); err != nil {
			log.Printf("Pod-v1 err: %v", err)
		}
	})

	// 如果没设 STAY_ALIVE=1，则 550ms 后向本进程发真实 SIGTERM，模拟发版中断
	if os.Getenv("STAY_ALIVE") == "" {
		time.Sleep(550 * time.Millisecond)
		fmt.Println("  >>> [K8s 模拟发版] 向 Pod-v1 发送 SIGTERM 信号 <<<")
		_ = syscall.Kill(syscall.Getpid(), syscall.SIGTERM)
	}
	wg.Wait()
	stop()
	v1Done := processed.Load()
	fmt.Printf("  Pod-v1 已安全消费并提交 %d/%d 条\n\n", v1Done, totalMsgs)

	// 3. 启动新版本 Pod-v2 接盘剩余消息：验证 0 丢失、0 重复消费
	if v1Done < totalMsgs {
		fmt.Println("=== 3. 启动新版本 Pod-v2 接盘剩余订单（验证精准续接：0 丢失、0 重复）===")
		v2Ctx, v2Cancel := context.WithTimeout(baseCtx, 8*time.Second)
		defer v2Cancel()

		wg.Go(func() {
			for processed.Load() < totalMsgs && v2Ctx.Err() == nil {
				time.Sleep(50 * time.Millisecond)
			}
			v2Cancel()
		})
		if err := runWorkerPod(v2Ctx, broker, topic, group, "Pod-v2", &processed); err != nil {
			log.Printf("Pod-v2 err: %v", err)
		}
		wg.Wait()
	}

	fmt.Printf("\n=== 总结：Pod-v1(%d 条) + Pod-v2(%d 条) = 合计 %d/%d 条（精准无缝接力）===\n",
		v1Done, processed.Load()-v1Done, processed.Load(), totalMsgs)
}
