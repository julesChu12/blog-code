// 第 ④ 站：Execution Trace（执行轨迹）示例
// 采集并打开时间轴视图：
//   cd examples/go && go test -run=TestOrderDetailTrace -trace=/tmp/order_trace.out ./diagnostics
//   go tool trace /tmp/order_trace.out
package diagnostics

import (
	"context"
	"runtime/trace"
	"sync"
	"testing"
	"time"
)

func TestOrderDetailTrace(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			// 用 Task + Region 在时间轴里标出“一次完整请求”和它的内部阶段
			ctx, task := trace.NewTask(context.Background(), "GET /order/detail")
			defer task.End()

			trace.WithRegion(ctx, "parseParams", func() {
				// 模拟一小段纯 CPU 计算（Running）
				_ = calcDiscount(1000, i)
			})

			trace.WithRegion(ctx, "waitDownstream", func() {
				// 模拟等待锁/下游响应（Waiting）
				time.Sleep(10 * time.Millisecond)
			})

			trace.WithRegion(ctx, "buildResponse", func() {
				_ = formatOrderLabelFast(Order{ID: i + 1, Amount: 299})
			})
		})
	}
	wg.Wait()
}
