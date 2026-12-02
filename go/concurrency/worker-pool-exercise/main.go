// worker-pool-exercise 练习用固定数量的 worker 批量处理记录。
// 在 examples/go 目录下运行 go run ./concurrency/worker-pool-exercise。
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
	jobs := make(chan int, queueCapacity)
	var wg sync.WaitGroup
	var completed atomic.Int64

	// TODO 1：启动 workerCount 个 worker。可以用 wg.Go 登记并启动。
	// 每个 worker 循环从 jobs 接收 ID，调用 pushToAPI，返回后给 completed 加一。
	for range workerCount {
		wg.Go(func() {
			for id := range jobs {
				pushToAPI(id)
				completed.Add(1)
			}
		})
	}
	// TODO 2：由主 goroutine 向 jobs 发送 1 到 taskCount 的 ID。
	for i := 1; i <= taskCount; i++ {
		jobs <- i
	}
	close(jobs) // 关闭 jobs，通知 worker 不再有新任务。

	// TODO 3：发送完毕后，让 worker 可以在读完队列时退出。

	wg.Wait()
	fmt.Printf("queueCapacity=%d completed=%d/%d\n", cap(jobs), completed.Load(), taskCount)
}
