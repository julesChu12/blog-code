# Go 网络与请求可靠性实战

| 主题 | 配套示例 | 运行命令 |
| --- | --- | --- |
| 裸 TCP 粘包复现与 4 字节长度头 `io.ReadFull` 分帧 | [`tcp-framing/`](tcp-framing/) | `go run -race ./network/tcp-framing` |
| `net/http/httptrace` 拆解 HTTPS 冷建连与长连接复用耗时 | [`httptrace-demo/`](httptrace-demo/) | `go run -race ./network/httptrace-demo` |
| `http.DefaultTransport` 连接池默认坑与复用率实测 | [`http-pool-pitfalls/`](http-pool-pitfalls/) | `go run -race ./network/http-pool-pitfalls` |
| `Idempotency-Key` 防重扣、总截止时间与重试预算 | [`reliable-retry/`](reliable-retry/) | `go run -race ./network/reliable-retry` |
| 熔断器三态机（Closed/Open/Half-Open）与舱壁隔离 | [`breaker-bulkhead/`](breaker-bulkhead/) | `go run -race ./network/breaker-bulkhead` |

示例使用 Go 1.25.8 标准库。从 `go/` 目录执行表中命令。前四组通过本机回环连接演示 TCP 或 HTTP；熔断与舱壁示例使用进程内函数模拟下游。耗时、每次裸读的字节数和退避尝试次数会随调度而变化。运行 `go test -race ./network/...` 可验证重试和熔断的边界。
