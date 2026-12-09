// gmp-startup 演示普通 Go 可执行程序的包初始化和 main 调用顺序。
// 在 examples/go 目录下运行 go run ./concurrency/gmp-startup。
package main

import "fmt"

func init() {
	fmt.Println("1. package main 的 init()")
}

func main() {
	fmt.Println("2. 用户写的 main()")
}
