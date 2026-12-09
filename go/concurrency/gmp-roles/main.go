// gmp-roles 在一个可控的时间点，观察 G、M、P 三者谁绑着谁、谁在闲着。
//
// 在 examples/go 目录下运行：
//
//	go run ./concurrency/gmp-roles
//	GODEBUG=schedtrace=500,scheddetail=1 go run ./concurrency/gmp-roles
//
// 第二种写法让 runtime 自己打印调度器快照：每个 P 的状态、绑定的 M，
// 每个 M 当前运行的 G，以及每个 G 的状态。这是本章最直接的观察手段。
package main

import (
	"fmt"
	"runtime"
	"strings"
	"time"
)

// busy 做纯 CPU 计算，不主动让出，会一直占着一个 M 和它绑定的 P，
// 直到被 sysmon 抢占（10ms 一次），抢完立刻又被选中，因为没别人排队。
func busy(d time.Duration) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
	}
}

// goroutineStates 打印每个 goroutine 的首行：编号 + 当前状态 + 等待原因。
// runtime.Stack(buf, true) 的 true 表示抓所有 goroutine，不只是当前这个。
func goroutineStates(title string) {
	buf := make([]byte, 1<<16)
	n := runtime.Stack(buf, true)
	fmt.Println("---- " + title + " ----")
	for _, line := range strings.Split(string(buf[:n]), "\n") {
		if strings.HasPrefix(line, "goroutine ") {
			fmt.Println("  " + strings.TrimSuffix(line, ":"))
		}
	}
}

func main() {
	// 只留 2 个 P，快照才看得清。返回的是修改前的值。
	before := runtime.GOMAXPROCS(2)
	fmt.Printf("GOMAXPROCS: %d -> %d\n", before, runtime.GOMAXPROCS(0))
	fmt.Printf("NumCPU: %d\n\n", runtime.NumCPU())

	// G1：纯计算。运行中，必须同时有 M 和 P。
	go func() { busy(3 * time.Second) }()

	// G2：阻塞在 channel 接收上。挂在 recvq 里，不要 M，也不要 P。
	parked := make(chan struct{})
	go func() { <-parked }()

	// G3：睡在 timer 上。同样不要 M 和 P，到点才被重新放回运行队列。
	go func() { time.Sleep(3 * time.Second) }()

	// 主 G 自己睡 1.2 秒：它一睡，手上那个 P 就没人用了，会被交回空闲池。
	time.Sleep(1200 * time.Millisecond)

	goroutineStates("t≈1.2s 快照")
	fmt.Printf("\nNumGoroutine = %d\n", runtime.NumGoroutine())
	close(parked)
}
