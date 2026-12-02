# Linux IO 模型与 Go netpoll

对应文章：[Linux IO 模型与 Go netpoll](https://blog.yunmengspace.com/posts/go/io-models-from-stuck-code-to-epoll/)。

从 Go 模块根目录运行以下命令。

| 示例                                     | 观察点                                       | 运行命令                                                                                    |
| ---------------------------------------- | -------------------------------------------- | ------------------------------------------------------------------------------------------- |
| [`netpoll-http`](netpoll-http)           | 用本地 HTTP 服务观察 accept 和请求 goroutine | `go run ./io-models/netpoll-http`                                                           |
| [`netpoll-sockets`](netpoll-sockets)     | 观察大量等待网络读的 goroutine               | `go run ./io-models/netpoll-sockets`                                                        |
| [`linux/readiness.c`](linux/readiness.c) | 在 Linux 上比较 select、poll 与 epoll        | `cc -std=c11 -Wall -Wextra io-models/linux/readiness.c -o /tmp/readiness && /tmp/readiness` |

对照 [阻塞系统调用](../gmp/syscall-handoff/) 时，可比较网络读等待与系统调用对线程数的影响。
