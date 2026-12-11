# Redis × MySQL 高并发实战

| 主题                         | 配套示例                                    | 运行命令                            |
| ---------------------------- | ------------------------------------------- | ----------------------------------- |
| 缓存击穿与 `singleflight`    | [`cache-breakdown/`](cache-breakdown/)      | `go run -race ./redis/cache-breakdown` |
| 热 Key 拆多副本与 Cluster 槽 | [`hotkey-replicas/`](hotkey-replicas/)      | `go run -race ./redis/hotkey-replicas` |
| 分布式锁并发压测与看门狗续期 | [`dist-lock/`](dist-lock/)                  | `go run -race ./redis/dist-lock`       |
| 锁失效故障复现与 MySQL 兜底  | [`lock-failures/`](lock-failures/)          | `go run -race ./redis/lock-failures`   |
| 高并发秒杀全链路与幂等回补   | [`seckill/`](seckill/)                      | `go run -race ./redis/seckill`         |
| 滑动窗口、令牌桶与 GCRA 限流 | [`rate-limiter/`](rate-limiter/)            | `go run -race ./redis/rate-limiter`    |
| Bitmap、HyperLogLog 与 ZSet  | [`classic-patterns/`](classic-patterns/)    | `go run -race ./redis/classic-patterns` |

所有示例默认连接本机 `127.0.0.1:6379` 的测试库 `DB 9`，退出时只删除本示例创建的 key（不执行 `FLUSHDB`）。仍建议在独立的一次性 Redis 容器中运行：

```sh
docker run --rm -d --name blog-examples-redis -p 127.0.0.1:6379:6379 redis:8.4
```

从 `go/` 目录执行上方 `go run -race` 命令即可复现文章中的实测结果。
