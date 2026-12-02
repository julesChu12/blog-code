// escape-pprof 对比「栈上不逃逸」与「看似局部却逃逸到堆」的两种写法，
// 并写出 heap profile，方便用 -gcflags="-m" 和 go tool pprof 观察。
package main

import (
	"fmt"
	"os"
	"runtime/pprof"
)

type logItem struct {
	ID   int
	Body [128]byte
}

// sink 模拟常见的日志/序列化接口（参数类型为 any），
// 用 //go:noinline 防止编译器内联后把接口装箱消掉，方便观察真实接口逃逸。
//
//go:noinline
func sink(v any) int {
	return len(fmt.Sprint(v))
}

// onStack 大小编译期确定（128 字节）且只在函数内使用，不逃逸到堆。
//
//go:noinline
func onStack(id int) int {
	var item logItem
	item.ID = id
	item.Body[0] = byte(id)
	return int(item.Body[0])
}

// escapeBySize 虽然没把 buf 返回出去，但长度 n 是运行期变量，
// 编译器无法确定大小，只能分配到堆上。
//
//go:noinline
func escapeBySize(n int) int {
	buf := make([]byte, n)
	buf[0] = 1
	return int(buf[0])
}

// escapeByAny 局部变量本身不大也没返回，但塞进了 any 接口，发生堆逃逸。
//
//go:noinline
func escapeByAny(id int) int {
	item := logItem{ID: id}
	return sink(item)
}

func main() {
	var sum int
	for i := range 20_000 {
		sum += onStack(i)
		sum += escapeBySize(256)
		sum += escapeByAny(i)
	}

	outPath := "/tmp/escape-allocs.pb.gz"
	f, err := os.Create(outPath)
	if err != nil {
		panic(err)
	}
	defer f.Close()

	if err := pprof.WriteHeapProfile(f); err != nil {
		panic(err)
	}
	fmt.Printf("done sum=%d, profile=%s\n", sum, outPath)
}
