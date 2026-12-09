// netpoll-http 用一个最小 HTTP 服务，把「请求接入 → netpoll 唤醒 → 交给某个 P」
// 这几个瞬间变成可以观察的输出。
//
// 观察三样东西：
//  1. goroutine 数量与状态的时间线：accept 的 G 平时挂在 [IO wait]，
//     请求到达后它短暂变成 [running]，并生出 serve 的 G。
//  2. handler 里直接读当前 P 的编号（runtime.procPin），看请求落在哪个 P 上。
//  3. 同时打两个请求时，会看到两个 serve G 分别落在两个 P 上。
//
// 在 examples/go 目录下运行：
//
//	go build -o /tmp/netpoll-http ./concurrency/netpoll-http
//	/tmp/netpoll-http
//
// 然后在另一个终端：
//
//	curl -s http://127.0.0.1:18080/ &
//	curl -s http://127.0.0.1:18080/ &
package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	_ "unsafe" // for go:linkname
)

// procPin 返回当前 goroutine 所在 P 的编号（runtime 内部函数，仅用于教学观察）。
// 它会把当前 M 的 locks 加一，必须配对调用 procUnpin。
//
//go:linkname procPin runtime.procPin
func procPin() int

//go:linkname procUnpin runtime.procUnpin
func procUnpin()

// busy 做纯计算，不主动让出。这样采样时能看到它处于 [running]，
// 而不是 [sleep] 或 [IO wait]。
func busy(d time.Duration) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
	}
}

// curGoid 从 runtime.Stack 的第一行解析出自己的 goroutine 编号。
func curGoid() string {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	s := strings.TrimPrefix(string(buf[:n]), "goroutine ")
	if i := strings.IndexByte(s, ' '); i > 0 {
		return s[:i]
	}
	return "?"
}

// stateLine 把所有 goroutine 的「状态」聚合一行，例如：
//
//	goroutines=3 [IO wait:1 running:1 sleep:1]
//
// 这样连续采样就能看出 accept 的 G 什么时候被唤醒、什么时候回去等。
func stateLine() string {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf[:], true)

	count := map[string]int{}
	for _, line := range strings.Split(string(buf[:n]), "\n") {
		if !strings.HasPrefix(line, "goroutine ") {
			continue
		}
		// 形如 "goroutine 18 [IO wait]:" 或 "goroutine 1 [running]:"
		start := strings.IndexByte(line, '[')
		end := strings.IndexByte(line, ']')
		if start < 0 || end < start {
			continue
		}
		count[line[start+1:end]]++
	}

	keys := make([]string, 0, len(count))
	for k := range count {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s:%d", k, count[k]))
	}
	return fmt.Sprintf("goroutines=%2d [%s]", runtime.NumGoroutine(), strings.Join(parts, " "))
}

func main() {
	runtime.GOMAXPROCS(2)

	ln, err := net.Listen("tcp", "127.0.0.1:18080")
	if err != nil {
		panic(err)
	}

	var mu sync.Mutex
	var handled int

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		handled++
		n := handled
		mu.Unlock()

		// 注意：procPin 会给当前 M 的 locks 加一，而 runtime.Stack(_, true)
		// 内部要 stopTheWorld，要求 locks == 0。所以必须在调 Stack 之前
		// 就把 pin 松开，否则会 fatal error: stopTheWorld: holding locks。
		pid := procPin()
		procUnpin()

		fmt.Printf("\n  >>> [HANDLER] 第 %d 个请求到达 | 本 goroutine=%s | 跑在 P%d 上 | 连接来自 %s\n",
			n, curGoid(), pid, r.RemoteAddr)
		fmt.Printf("      %s\n", stateLine())

		busy(1200 * time.Millisecond) // 占住这个 P，让采样抓到 [running]

		fmt.Printf("  <<< [HANDLER] 第 %d 个请求处理完毕，返回响应\n\n", n)
		io.WriteString(w, "ok\n")
	})

	fmt.Printf("[MAIN] GOMAXPROCS=%d NumCPU=%d\n", runtime.GOMAXPROCS(0), runtime.NumCPU())
	fmt.Printf("[MAIN] 监听 %s\n", ln.Addr())

	go func() { http.Serve(ln, mux) }()
	time.Sleep(150 * time.Millisecond)

	fmt.Println("[MAIN] 服务就绪。下面每 250ms 采一次样；现在去打请求：")
	fmt.Println("       curl -s http://127.0.0.1:18080/ &")
	fmt.Println("       curl -s http://127.0.0.1:18080/ &")
	fmt.Println()

	start := time.Now()
	for i := 0; i < 32; i++ {
		fmt.Printf("  t=%4dms  %s\n", time.Since(start).Milliseconds(), stateLine())
		time.Sleep(250 * time.Millisecond)
	}

	fmt.Printf("\n[MAIN] 共处理 %d 个请求，结束\n", handled)
}