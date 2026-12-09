# Mutex、RWMutex 与原子操作

对应文章：[Mutex、RWMutex 与原子操作](https://blog.yunmengspace.com/posts/go/mutex-from-counter-to-lock/)。

从 Go 模块根目录运行以下命令。

| 示例                                         | 观察点                                             | 运行命令                                   |
| -------------------------------------------- | -------------------------------------------------- | ------------------------------------------ |
| [`race-counter`](race-counter)               | 用竞态检测器观察未同步的计数器，预期报错           | `go run -race ./mutex/race-counter`        |
| [`counter-mutex`](counter-mutex)             | 用 Mutex 保护计数                                  | `go run -race ./mutex/counter-mutex`       |
| [`counter-atomic`](counter-atomic)           | 用原子加法保护计数                                 | `go run -race ./mutex/counter-atomic`      |
| [`transfer-mutex`](transfer-mutex)           | 保护转账前后的总额约束                             | `go run ./mutex/transfer-mutex`            |
| [`stock-oversell`](stock-oversell)           | 对比超卖、加锁与 CAS                               | `go run ./mutex/stock-oversell`            |
| [`stock-cas`](stock-cas)                     | 用 CAS 原子扣减库存                                | `go run ./mutex/stock-cas`                 |
| [`lock-scope`](lock-scope)                   | 对比临界区的范围，可传入 narrow 或 recursive       | `go run ./mutex/lock-scope wide`           |
| [`lock-loop-defer`](lock-loop-defer)         | 复现循环内 defer 解锁导致的死锁，预期报错          | `go run ./mutex/lock-loop-defer`           |
| [`lock-order-deadlock`](lock-order-deadlock) | 按固定顺序加锁，可传入 deadlock 复现故障           | `go run ./mutex/lock-order-deadlock fixed` |
| [`mutex-state`](mutex-state)                 | 观察锁竞争时的状态变化                             | `go run ./mutex/mutex-state`               |
| [`mutex-starvation`](mutex-starvation)       | 观察锁的饥饿模式                                   | `go run ./mutex/mutex-starvation`          |
| [`rwmutex-cache`](rwmutex-cache)             | 对照并发读与写者优先，可传入 writers 或 preference | `go run ./mutex/rwmutex-cache readers`     |
