// worker-pool 模拟用固定数量的 worker 批量向下游推送记录。
// 在 examples/go 目录下运行 go run ./concurrency/worker-pool。
package main

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

const (
	taskCount     = 1000
	workerCount   = 20
	queueCapacity = 20
)

// pushToAPI 模拟推送一条记录，每次耗时 50 毫秒。
func pushToAPI(_ int) {
	time.Sleep(50 * time.Millisecond)
}

func main() {
	// jobs 里存放待处理的记录编号，缓冲区最多容纳 20 条。
	jobs := make(chan int, queueCapacity)
	var wg sync.WaitGroup
	var completed atomic.Int64

	start := time.Now()
	for range workerCount {
		wg.Go(func() {
			// 每个 worker 处理完当前记录后才接收下一条。
			// jobs 关闭且缓冲区读完时，range 结束，worker 退出。
			for id := range jobs {
				pushToAPI(id)
				completed.Add(1)
			}
		})
	}

	submitStart := time.Now()
	for id := 1; id <= taskCount; id++ {
		// 队列满时，主 goroutine 在这次发送上等待 worker 取走一条记录。
		jobs <- id
	}
	submitElapsed := time.Since(submitStart)

	// 主 goroutine 是唯一的发送方。发完全部记录后关闭队列，再等 worker 退出。
	close(jobs)
	// 此时 worker 还可能在取任务。len(jobs) 是这一刻缓冲区里的记录数。
	fmt.Printf("after close queued=%d completed=%d\n", len(jobs), completed.Load())
	wg.Wait()

	fmt.Printf("workers=%d queueCapacity=%d submitted=%d completed=%d submitElapsed=%s elapsed=%s\n",
		workerCount, cap(jobs), taskCount, completed.Load(),
		submitElapsed.Round(time.Millisecond), time.Since(start).Round(time.Millisecond))
}
