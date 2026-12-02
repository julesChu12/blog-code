// semaphore-limit 用批量提交任务模拟信号量的两种领取位置。
//
// 运行（在 examples/go 目录下）：
//
//	go run ./concurrency/semaphore-limit -mode unlimited
//	go run ./concurrency/semaphore-limit -mode limited
//	go run ./concurrency/semaphore-limit -mode limited-inside
//
// limited 由主 goroutine 先领取令牌，再启动任务。
// limited-inside 先启动任务，由任务 goroutine 领取令牌。
// 两种模式都要求任务持有令牌后才能调用下游。
// peak 统计调用区间内的任务峰值，inFlightPeak 还计入已派发、仍在等令牌的任务。
package main

import (
	"flag"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

const (
	taskCount        = 1000 // 10 万个批量任务的缩小版，便于本地观察。
	concurrencyLimit = 20
)

// pushToAPI 模拟一次耗时 50ms 的下游调用。
func pushToAPI(id int) {
	time.Sleep(50 * time.Millisecond)
}

func main() {
	mode := flag.String("mode", "unlimited", "unlimited | limited | limited-inside")
	flag.Parse()
	acquireInside := *mode == "limited-inside"

	var (
		wg           sync.WaitGroup
		running      atomic.Int64 // 从进入调用区间到下游调用返回之间的任务数。
		peak         atomic.Int64 // running 的历史最大值。
		inFlight     atomic.Int64 // 从即将启动到任务处理完毕之间的任务数，包含领令牌的等待时间。
		inFlightPeak int64        // 只有提交方在派发时更新峰值。
	)

	// sem 存放当前可用的令牌。每个空结构体代表一个令牌。
	// 预填 20 个令牌后，接收一个值就是领取，发送一个值就是归还。
	// unlimited 模式保留 nil，跳过令牌的领取与归还。
	var sem chan struct{}
	if *mode == "limited" || acquireInside {
		// make 设置缓冲区容量，刚创建时 len(sem) 为 0。
		sem = make(chan struct{}, concurrencyLimit)
		// 每次发送放入一个令牌。循环结束时 len(sem) 等于 concurrencyLimit。
		for range concurrencyLimit {
			sem <- struct{}{}
		}
	}

	start := time.Now()
	for i := range taskCount {
		// limited 在主 goroutine 里领取。缓冲区为空时，主 goroutine
		// 停在这里，等已有任务归还令牌后才执行下面的 go 语句。
		if sem != nil && !acquireInside {
			// 领取令牌，缓冲区为空时阻塞等待。
			<-sem
		}

		// 先登记再启动，这样任务即使马上结束，Done 也有对应的 Add。
		// 此时便计入 inFlight，所以在 goroutine 内等待令牌的任务也会被统计。
		wg.Add(1)
		inFlightPeak = max(inFlightPeak, inFlight.Add(1))
		go func(id int) {
			// limited-inside 在任务 goroutine 里领取。缓冲区为空时，
			// 当前任务在这里等，主 goroutine 仍可继续启动后续任务。
			if acquireInside {
				<-sem
			}

			// 两种限并发模式走到这里时都已领到令牌。
			// 退出时先记下任务已处理完，再归还令牌，最后通知 WaitGroup。
			defer func() {
				inFlight.Add(-1)
				if sem != nil {
					sem <- struct{}{}
				}
				wg.Done()
			}()

			// 限并发模式领到令牌才计入 running。多个任务可以同时更新 peak，
			// CAS 失败表示有其他任务更新了值，重新读取后再和 cur 比较。
			cur := running.Add(1)
			for {
				old := peak.Load()
				if cur <= old || peak.CompareAndSwap(old, cur) {
					break
				}
			}
			// defer 后登记的先执行。先从 running 减一，再归还令牌，
			// 后续任务领到令牌并计入 running 时，旧任务已经退出统计。
			defer running.Add(-1)

			pushToAPI(id)
		}(i)
	}
	// 全部任务都登记之后再等待，直到每个任务完成清理并调用 Done。
	wg.Wait()

	fmt.Printf("mode=%s tasks=%d semCap=%d peak=%d inFlightPeak=%d elapsed=%s\n",
		*mode, taskCount, cap(sem), peak.Load(), inFlightPeak, time.Since(start).Round(time.Millisecond))
}
