# MySQL

| 文章主题         | 配套示例                                     |
| ---------------- | -------------------------------------------- |
| 查询、索引与分页 | [执行计划与 Go 游标分页](cursor-pagination/) |
| 事务、MVCC 与锁  | [并发扣款、死锁与修复](tx-locks/)            |

在独立的 MySQL 8.4 示例数据库中运行。以下命令从 Go 模块根目录启动一个使用本地示例口令的容器。

```sh
docker run --rm -d --name blog-examples-mysql -p 127.0.0.1:3307:3306 \
  -e MYSQL_ROOT_PASSWORD=example-only -e MYSQL_DATABASE=blog_examples mysql:8.4

export MYSQL_DSN='root:example-only@tcp(127.0.0.1:3307)/blog_examples'
```

等容器启动后按各示例说明运行。完成后可用 `docker stop blog-examples-mysql` 停止示例容器。
