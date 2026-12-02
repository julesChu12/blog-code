# 并发限流与 worker pool

从 Go 模块根目录运行以下命令。

| 示例                                           | 观察点                                | 运行命令                                          |
| ---------------------------------------------- | ------------------------------------- | ------------------------------------------------- |
| [`semaphore-limit`](semaphore-limit)           | 用带缓冲 channel 限制同时执行的任务数 | `go run ./concurrency/semaphore-limit`            |
| [`worker-pool`](worker-pool)                   | 用固定数量的 worker 处理任务          | `go run ./concurrency/worker-pool`                |
| [`worker-pool-exercise`](worker-pool-exercise) | 验证有界队列与任务完整性              | `go run -race ./concurrency/worker-pool-exercise` |

旧文章从此处进入时，可继续查看 [Channel](../channel/)、[Context](../context/) 或 [Mutex 与原子操作](../mutex/)。
