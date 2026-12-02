# Slice

对应文章：[Slice](https://blog.yunmengspace.com/posts/go/slice-from-creation-to-growth/)。

从 Go 模块根目录运行以下命令。

| 示例                       | 观察点                          | 运行命令                    |
| -------------------------- | ------------------------------- | --------------------------- |
| [`make-paths`](make-paths) | 对比 nil、make 与 make 指定容量 | `go run ./slice/make-paths` |
| [`sharing`](sharing)       | 比较 append 前后的底层数组共享  | `go run ./slice/sharing`    |
| [`growth`](growth)         | 观察扩容前后的长度和容量        | `go run ./slice/growth`     |
| [`internals`](internals)   | 观察描述符复制、切片和指针元素  | `go run ./slice/internals`  |
| [`escape`](escape)         | 观察固定与动态容量的逃逸分析    | `go run ./slice/escape`     |
