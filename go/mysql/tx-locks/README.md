# MySQL 事务、MVCC 与锁

对应文章《从一条 UPDATE 到 InnoDB 锁：重新理解 MySQL 事务底层》。

先按 [MySQL 环境说明](../) 启动示例数据库。程序使用自己创建的 `tx_accounts` 表复现交叉持锁死锁和更新丢失，并对照悲观锁与原子条件更新。

```sh
go run ./mysql/tx-locks
```

预期看到一个事务因死锁收到 `Error 1213`。两种扣款修复均应成功 10 次、拒绝 5 次，最终余额为 0。
