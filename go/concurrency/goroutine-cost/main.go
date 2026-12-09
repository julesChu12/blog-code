// goroutine-cost 测量「阻塞的 goroutine 到底占多少资源」。
//
// 在 examples/go 目录下运行：
//
//	go build -o /tmp/goroutine-cost ./concurrency/goroutine-cost && /tmp/goroutine-cost
//
// 做法：启动 n 个 goroutine，全部阻塞在同一个无缓冲 channel 的接收上，
// 永远不会有数据来，所以它们会一直停在 _Gwaiting。
// 前后各读一次 MemStats，差值就是这 n 个阻塞 G 的真实成本。
package main

import (
	"fmt"
	"runtime"
	"time"
)

func main() {
	const n = 100_000

	var before, after runtime.MemStats
	runtime.GC() // 先清一遍，避免上一次的垃圾算进差值
	runtime.ReadMemStats(&before)

	never := make(chan struct{}) // 无缓冲，且永远没人发送
	start := time.Now()
	for range n {
		go func() { <-never }()
	}
	// 等所有 G 都停进 channel 的 recvq，NumGoroutine 达到 n+1（含主 G）
	for runtime.NumGoroutine() < n+1 {
		runtime.Gosched()
	}
	elapsed := time.Since(start)

	runtime.ReadMemStats(&after)

	heapDelta := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	stackDelta := int64(after.StackSys) - int64(before.StackSys)
	total := heapDelta + stackDelta

	fmt.Printf("GOMAXPROCS      = %d\n", runtime.GOMAXPROCS(0))
	fmt.Printf("NumGoroutine    = %d\n", runtime.NumGoroutine())
	fmt.Printf("创建+阻塞耗时    = %v\n", elapsed.Round(time.Millisecond))
	fmt.Printf("HeapAlloc 增量   = %.1f MiB\n", float64(heapDelta)/1024/1024)
	fmt.Printf("StackSys 增量    = %.1f MiB\n", float64(stackDelta)/1024/1024)
	fmt.Printf("合计             = %.1f MiB，平均每个阻塞 G ≈ %d 字节\n",
		float64(total)/1024/1024, total/n)

	// 这些 G 阻塞期间，主 G 还能正常跑：它们不占 P，也不占 M。
	fmt.Printf("\n主 G 仍然在运行，说明 %d 个阻塞 G 没有吃掉任何 P。\n", n)
}
