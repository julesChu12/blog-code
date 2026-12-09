// gmp-syscall-handoff 观察 goroutine 卡在系统调用里时，P 如何和 M 解绑。
//
// GOMAXPROCS 设成 2，但启动 4 个会长时间阻塞在内核里的读操作。
// 预期：gomaxprocs 始终是 2，threads 会涨到 7 左右，
// 并能看到 P 的 status=2（_Psyscall）且 m=nil —— P 已经被交出去了。
//
// 为什么用 /dev/urandom：它不是可 poll 的 fd，Go 没法用 netpoll 处理它，
// 只能让 M 真的陷进内核，这正是我们要观察的情况。
// 对比：socket、pipe 会被设成非阻塞 fd 并注册进 netpoll，
// 那时 G 会 park，M 立刻去跑别的 G，线程数不会涨。
//
// 在 examples/go 目录下运行：
//
//	go build -o /tmp/gmp-syscall-handoff ./concurrency/gmp-syscall-handoff
//	GODEBUG=schedtrace=400,scheddetail=1 /tmp/gmp-syscall-handoff
package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"time"
)

const (
	readers   = 4
	bytesEach = 512 << 20 // 每个读 512 MiB，本机大约两三秒
)

func main() {
	runtime.GOMAXPROCS(2)
	fmt.Printf("GOMAXPROCS = %d, readers = %d\n", runtime.GOMAXPROCS(0), readers)
	fmt.Println("观察点：threads 会不会超过 gomaxprocs")

	for i := range readers {
		go func(i int) {
			f, err := os.Open("/dev/urandom")
			if err != nil {
				panic(err)
			}
			defer f.Close()
			n, _ := io.CopyN(io.Discard, f, bytesEach)
			fmt.Printf("  reader-%d 读完 %d MiB\n", i, n>>20)
		}(i)
	}

	time.Sleep(5 * time.Second)
	fmt.Println("结束")
}
