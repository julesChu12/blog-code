# MQ 消息队列可靠性、幂等与消费治理实战

| 主题 | 配套示例 | 运行命令 |
| --- | --- | --- |
| 分区、跨组广播与消费者扩容上限 | [`kafka-basics/`](kafka-basics/) | `go run -race ./mq/kafka-basics` |
| MySQL 本地消息表 Outbox 与两端 ACK | [`outbox-reliable/`](outbox-reliable/) | `go run -race ./mq/outbox-reliable` |
| 重复投递、唯一键防重表与状态机幂等 | [`idempotent-consumer/`](idempotent-consumer/) | `go run -race ./mq/idempotent-consumer` |
| 局部保序、瞬态退避重试与死信队列 DLQ | [`order-dlq/`](order-dlq/) | `go run -race ./mq/order-dlq` |
| 7×24 常驻消费与 `SIGTERM` 优雅停机 | [`graceful-consumer/`](graceful-consumer/) | `go run -race ./mq/graceful-consumer` |

所有示例基于 **Go 1.25.8 + `franz-go`** 编写，默认连接本机 Kafka（`127.0.0.1:9092`，可通过 `KAFKA_BROKERS` 覆盖）；其中 `outbox-reliable` 与 `idempotent-consumer` 需同时连接本机 MySQL 8.4（默认 `root:root@tcp(127.0.0.1:3306)/mq_demo?parseTime=true`，可通过 `MYSQL_DSN` 覆盖），示例表会在退出时自动清理。

启动临时 Kafka 3.9（KRaft 单节点，无需 ZooKeeper）与 MySQL 8.4 容器参考：

```sh
docker run --rm -d --name blog-examples-kafka -p 127.0.0.1:9092:9092 \
  -e KAFKA_NODE_ID=1 \
  -e KAFKA_PROCESS_ROLES=broker,controller \
  -e KAFKA_LISTENERS=PLAINTEXT://:9092,CONTROLLER://:9093 \
  -e KAFKA_ADVERTISED_LISTENERS=PLAINTEXT://127.0.0.1:9092 \
  -e KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER \
  -e KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=CONTROLLER:PLAINTEXT,PLAINTEXT:PLAINTEXT \
  -e KAFKA_CONTROLLER_QUORUM_VOTERS=1@localhost:9093 \
  -e KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1 \
  -e KAFKA_TRANSACTION_STATE_LOG_REPLICATION_FACTOR=1 \
  -e KAFKA_TRANSACTION_STATE_LOG_MIN_ISR=1 \
  apache/kafka:3.9.0

docker run --rm -d --name blog-examples-mysql -p 127.0.0.1:3306:3306 \
  -e MYSQL_ROOT_PASSWORD=root -e MYSQL_DATABASE=mq_demo mysql:8.4
```

从 `go/` 目录执行上方 `go run -race` 命令即可复现两篇文章中的实测输出；其中 `graceful-consumer` 默认会在消费中途向自身发送 `SIGTERM` 演示无缝接力，若想体验常驻拉取等待手动 `Ctrl+C`，可附加 `STAY_ALIVE=1`。
