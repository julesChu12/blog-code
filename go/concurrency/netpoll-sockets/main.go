// netpoll-sockets 验证：阻塞在 socket 上的 goroutine 不占线程。
//
// 对比 examples/go/concurrency/gmp-syscall-handoff：那里 4 个 goroutine 读文件，
// 线程数从 2 涨到 7。这里是 300 个 goroutine 读 socket，线程数应该基本不动——
// 因为 socket 注册进了 netpoll，G 是 park 掉的，而文件读只能让 M 真的陷进内核。
//
// 在 examples/go 目录下运行：
//
//	go build -o /tmp/netpoll-sockets ./concurrency/netpoll-sockets
//	GODEBUG=schedtrace=1000 /tmp/netpoll-sockets
package main

import (
	"fmt"
	"net"
	"runtime"
	"time"
)

const conns = 300

func main() {
	runtime.GOMAXPROCS(2)
	fmt.Printf("GOMAXPROCS=%d\n", runtime.GOMAXPROCS(0))

	ln, err := net.Listen("tcp", "127.0.0.1:18081")
	if err != nil {
		panic(err)
	}

	// 服务端只 accept、不读也不写，也不为每个连接起 goroutine。
	var held []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			held = append(held, c)
		}
	}()

	// 客户端建立 conns 个连接，每个都在 Read 上阻塞。
	// 服务端永远不写，所以这些 G 会一直挂在 netpoll 上。
	buf := make([]byte, 1)
	for range conns {
		go func() {
			c, err := net.Dial("tcp", "127.0.0.1:18081")
			if err != nil {
				return
			}
			c.Read(buf) // 永远等不到数据
		}()
	}

	time.Sleep(2 * time.Second)
	fmt.Printf("NumGoroutine = %d\n", runtime.NumGoroutine())
	fmt.Printf("观察点：threads 应该远小于 %d\n", conns)

	time.Sleep(4 * time.Second)
}