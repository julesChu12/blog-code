# Go 文章示例

按文章主题查找可运行程序和实验。各专题的 README 列出了示例、观察点和运行方式。

```sh
go run ./slice/sharing
go test ./...
```

使用 Go 1.25.8 或更新版本，从本目录执行命令。

| 专题                       | 示例目录                       |
| -------------------------- | ------------------------------ |
| Slice                      | [`slice/`](slice/)             |
| String                     | [`string/`](string/)           |
| Interface                  | [`interface/`](interface/)     |
| Map                        | [`map/`](map/)                 |
| Channel 与 select          | [`channel/`](channel/)         |
| Context                    | [`context/`](context/)         |
| Mutex、RWMutex 与原子操作  | [`mutex/`](mutex/)             |
| 并发限流与 worker pool     | [`concurrency/`](concurrency/) |
| GMP 调度                   | [`gmp/`](gmp/)                 |
| Linux IO 模型与 Go netpoll | [`io-models/`](io-models/)     |
| 内存分配与 GC              | [`memory/`](memory/)           |
| 性能诊断                   | [`diagnostics/`](diagnostics/) |
| MySQL 查询、索引、事务与锁 | [`mysql/`](mysql/)             |
| Redis 高并发缓存、锁与秒杀 | [`redis/`](redis/)             |
| MQ 消息队列可靠性与消费治理 | [`mq/`](mq/)                   |
| Go 网络与请求可靠性         | [`network/`](network/)         |
