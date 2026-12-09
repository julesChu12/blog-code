# MySQL 查询、索引与分页

对应文章《从一条慢 SQL 到游标分页：重新理解 MySQL 查询与索引》。

先按 [MySQL 环境说明](../) 启动示例数据库，再从 Go 模块根目录运行。[`setup.sql`](setup.sql) 只需在空库执行一次，写入 10,000 条合成记录。[`explain.sql`](explain.sql) 对比覆盖索引、联合索引排序、偏移与游标分页。

```sh
docker exec -i -e MYSQL_PWD=example-only blog-examples-mysql \
  mysql --default-character-set=utf8mb4 -uroot blog_examples < mysql/cursor-pagination/setup.sql

docker exec -i -e MYSQL_PWD=example-only blog-examples-mysql \
  mysql -uroot blog_examples < mysql/cursor-pagination/explain.sql

go test -v ./mysql/cursor-pagination
go run ./mysql/cursor-pagination
```

Go 程序输出前两页。第二页会接着第一页末尾的 `(updated_at, id)` 继续。耗时随环境和样本规模变化。
