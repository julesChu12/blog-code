# GMP 调度

对应文章：[GMP 调度](https://blog.yunmengspace.com/posts/go/gmp-from-goroutine-to-scheduler/)。

从 Go 模块根目录运行以下命令。

| 示例                                 | 观察点                            | 运行命令                                                            |
| ------------------------------------ | --------------------------------- | ------------------------------------------------------------------- |
| [`roles`](roles)                     | 观察 GOMAXPROCS 和调度状态        | `go run ./gmp/roles`                                                |
| [`startup`](startup)                 | 观察 Go 进程启动时的执行顺序      | `go run ./gmp/startup`                                              |
| [`first-run`](first-run)             | 观察 goroutine 第一次被调度       | `go run ./gmp/first-run`                                            |
| [`goroutine-cost`](goroutine-cost)   | 估计大量阻塞 goroutine 的内存开销 | `go run ./gmp/goroutine-cost`                                       |
| [`who-decides`](who-decides)         | 输出阻塞调用栈，预期触发 panic    | `GOTRACEBACK=system go run ./gmp/who-decides`                       |
| [`syscall-handoff`](syscall-handoff) | 结合调度日志观察阻塞系统调用      | `GODEBUG=schedtrace=400,scheddetail=1 go run ./gmp/syscall-handoff` |

网络轮询示例见 [IO 模型专题](../io-models/)。
