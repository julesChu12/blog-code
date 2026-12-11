# 性能诊断

对应文章：[性能诊断](https://blog.yunmengspace.com/posts/go/benchmark-pprof-and-trace/)。

从 Go 模块根目录运行以下命令。

| 示例                                                     | 观察点                 | 运行命令                                                                                                                   |
| -------------------------------------------------------- | ---------------------- | -------------------------------------------------------------------------------------------------------------------------- |
| [`order_bench_test.go`](order_bench_test.go)             | 运行基准并查看分配次数 | `go test -run '^$' -bench . -benchmem ./diagnostics`                                                                       |
| [`order_cpu_test.go`](order_cpu_test.go)                 | 采集 CPU 样本          | `go test -cpuprofile /tmp/order-cpu.pb.gz -o /tmp/diagnostics.test ./diagnostics`                                          |
| [`order_block_mutex_test.go`](order_block_mutex_test.go) | 比较同步等待和锁竞争   | `go test -blockprofile /tmp/order-block.pb.gz -mutexprofile /tmp/order-mutex.pb.gz -o /tmp/diagnostics.test ./diagnostics` |
| [`order_trace_test.go`](order_trace_test.go)             | 用 trace 查看事件时序  | `go test -trace /tmp/order-trace.out ./diagnostics`                                                                        |
| [`pprof-server`](pprof-server/)                          | 本机独立 pprof 监听器  | `go run ./diagnostics/pprof-server`                                                                                        |
