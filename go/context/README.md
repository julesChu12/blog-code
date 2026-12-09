# Context

对应文章：[Context](https://blog.yunmengspace.com/posts/go/context-from-request-to-cancellation/)。

从 Go 模块根目录运行以下命令。

| 示例                       | 观察点                           | 运行命令                      |
| -------------------------- | -------------------------------- | ----------------------------- |
| [`lifecycle`](lifecycle)   | 把取消信号传给后台任务           | `go run ./context/lifecycle`  |
| [`timeout`](timeout)       | 限制任务运行时间                 | `go run ./context/timeout`    |
| [`cancel`](cancel)         | 观察父子 context 的取消传播      | `go run ./context/cancel`     |
| [`cause`](cause)           | 比较取消原因和截止时间           | `go run ./context/cause`      |
| [`http`](http)             | 观察 HTTP 请求的取消边界         | `go run ./context/http`       |
| [`query`](query)           | 共享截止时间并发查询             | `go run ./context/query`      |
| [`responsive`](responsive) | 对比定期检查取消和忽略取消的任务 | `go run ./context/responsive` |
