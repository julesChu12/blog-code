// gmp-first-run 演示 go 语句的参数求值、创建包装函数和子 goroutine 运行。
// 在 examples/go 目录下运行 go run ./concurrency/gmp-first-run。
package main

import (
	"fmt"
	"runtime"
)

func prepare() int {
	fmt.Println("main: 准备查询参数")
	return 42
}

func query(id int, done chan<- struct{}) {
	fmt.Printf("query: 开始查询记录 %d\n", id)
	close(done)
}

func main() {
	// 用一个 P 观察调度。main 等待完成通知时，query 可以在这个 P 上运行。
	runtime.GOMAXPROCS(1)
	done := make(chan struct{})
	go query(prepare(), done)
	<-done
	fmt.Println("main: 收到查询完成通知")
}
