// gmp-who-decides 打印阻塞 goroutine 的完整调用栈，包含 runtime 自己的帧，
// 用来验证两件事：
//
//  1. 阻塞的 G 是「自己调用 runtime.gopark 走进去的」，不是被外部按停的；
//  2. 它此刻 m=nil，已经不挂在任何 M 上了。
//
// 为什么用 panic 而不是 runtime.Stack：runtime.Stack 内部硬编码
// g0.m.traceback = 1，会强制覆盖 GOTRACEBACK 设置，所以永远看不到
// runtime.* 帧。只有 panic 的崩溃转储会按 GOTRACEBACK 打印。
//
// 在 examples/go 目录下运行：
//
//	go build -o /tmp/gmp-who-decides ./concurrency/gmp-who-decides
//	GOTRACEBACK=system /tmp/gmp-who-decides
package main

import (
	"fmt"
	"time"
)

func main() {
	never := make(chan struct{}) // 永远没人发送

	go func() { <-never }() // G-A：会 park 在 channel 的 recvq 上
	go func() { time.Sleep(time.Hour) }()

	time.Sleep(100 * time.Millisecond) // 等两个 G 都确实停住
	fmt.Println("即将 panic，观察所有 goroutine 的完整栈")
	panic("dump all stacks")
}
