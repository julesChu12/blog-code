// 第 ⑤ 站：生产环境安全暴露 pprof 的独立协程示例
//
// 运行方式：
//   cd examples/go && go run ./diagnostics/pprof-server
//
// 验证端口隔离（另开一个终端）：
//   curl -i http://127.0.0.1:8080/order/detail    # 业务端口正常 200
//   curl -i http://127.0.0.1:8080/debug/pprof/    # 业务端口应返回 404（未泄露）
//   curl -s http://127.0.0.1:6060/debug/pprof/ | head -n 10   # 仅本机/内网管理端口可访问
//
// 线上交互采样示例：
//   go tool pprof -top -cum "http://127.0.0.1:6060/debug/pprof/profile?seconds=5"
package main

import (
	"fmt"
	"log"
	"net/http"
	"net/http/pprof"
	"time"
)

func startPprofServer() {
	// 1. 显式创建独立 ServeMux，不依赖 http.DefaultServeMux；
	//    即使工程里某处引入了 _ "net/http/pprof"，也不会污染业务路由。
	pprofMux := http.NewServeMux()
	pprofMux.HandleFunc("/debug/pprof/", pprof.Index)
	pprofMux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	pprofMux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	pprofMux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	pprofMux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	srv := &http.Server{
		// 2. 只绑定本机回环地址（或内网管理网卡），不监听 0.0.0.0 暴露到公网
		Addr:              "127.0.0.1:6060",
		Handler:           pprofMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Println("pprof server listening on http://127.0.0.1:6060/debug/pprof/")
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		// pprof 端口异常不应静默吞掉，也不建议直接 panic 拖垮主业务
		log.Printf("pprof server stopped: %v", err)
	}
}

func main() {
	// 单独起一个 goroutine 跑内网诊断端口，不阻塞主业务监听
	go startPprofServer()

	// 业务服务器使用自己独立的 ServeMux，绝不传 nil 复用 DefaultServeMux
	bizMux := http.NewServeMux()
	bizMux.HandleFunc("/order/detail", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `{"order_id":1001,"status":"paid"}`)
	})

	bizSrv := &http.Server{
		Addr:              ":8080",
		Handler:           bizMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Println("business server listening on http://127.0.0.1:8080")
	log.Fatal(bizSrv.ListenAndServe())
}
