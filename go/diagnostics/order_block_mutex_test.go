// 第 ③ 站：block 与 mutex Profile 对照示例
// 同时采集两份样本并对比：
//   cd examples/go && go test -run=^$ -bench=BenchmarkOrderCacheLock -benchtime=200ms \
//     -blockprofile=/tmp/order_block.pb.gz -mutexprofile=/tmp/order_mutex.pb.gz ./diagnostics
//   go tool pprof -top /tmp/order_block.pb.gz   # 看谁等得最惨（记在 Lock() 上）
//   go tool pprof -top /tmp/order_mutex.pb.gz   # 看谁占着锁不放（记在 Unlock() 上）
package diagnostics

import (
	"sync"
	"testing"
	"time"
)

type orderCache struct {
	mu sync.Mutex
}

func (c *orderCache) readSlowUnderLock() {
	c.mu.Lock()
	time.Sleep(2 * time.Millisecond) // 模拟持锁期间做了慢操作
	c.mu.Unlock()
}

func BenchmarkOrderCacheLock(b *testing.B) {
	var c orderCache
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			c.readSlowUnderLock()
		}
	})
}
