# Channel 与 select

对应文章：[Channel 与 select](https://blog.yunmengspace.com/posts/go/channel-from-hchan-to-close/)。

从 Go 模块根目录运行以下命令。

| 示例                                       | 观察点                                | 运行命令                              |
| ------------------------------------------ | ------------------------------------- | ------------------------------------- |
| [`hello`](hello)                           | 在 goroutine 之间发送一个值           | `go run ./channel/hello`              |
| [`buffer`](buffer)                         | 观察缓冲区对发送的影响                | `go run ./channel/buffer`             |
| [`close`](close)                           | 读取已关闭 channel 并观察 ok          | `go run ./channel/close`              |
| [`multiple`](multiple)                     | 等待多个生产者发送                    | `go run ./channel/multiple`           |
| [`fanout-query`](fanout-query)             | 并发发起查询并汇总返回值              | `go run ./channel/fanout-query`       |
| [`fan-in-nil-channel`](fan-in-nil-channel) | 用 nil 关闭 select 中已退出的分支     | `go run ./channel/fan-in-nil-channel` |
| [`select-basic`](select-basic)             | 观察 select 在多个分支之间选择        | `go run ./channel/select-basic`       |
| [`select-closed-nil`](select-closed-nil)   | 对照关闭和 nil channel 的 select 行为 | `go run ./channel/select-closed-nil`  |
| [`select-timeout`](select-timeout)         | 用 select 处理超时                    | `go run ./channel/select-timeout`     |
