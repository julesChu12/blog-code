# Rust 所有权与借用

对应文章《示例：从 Go 走向 Rust，先理解所有权与借用》。

从示例仓库根目录编译运行。

```sh
rustc --edition=2021 rust/ownership/main.rs -o /tmp/ownership
/tmp/ownership
```

观察 `byte_len` 借用字符串后仍可读取原值，以及随后将所有权移动到新变量。
