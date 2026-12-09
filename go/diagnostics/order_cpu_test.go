// 第 ② 站：CPU Profile 采样与 flat / cum 对照示例
// 采集并对比两种排序：
//   cd examples/go && go test -run=^$ -bench=BenchmarkBuildDetailResp -cpuprofile=/tmp/order_cpu.pb.gz ./diagnostics
//   go tool pprof -top -nodecount=8 /tmp/order_cpu.pb.gz        # 默认按 flat 排序（常见底层库占顶）
//   go tool pprof -top -cum -nodecount=10 /tmp/order_cpu.pb.gz  # 按 cum 排序（立刻看到 buildDetailResp/calcOrderSign）
//   go tool pprof -list=calcOrderSign /tmp/order_cpu.pb.gz      # 定位具体行
package diagnostics

import (
	"crypto/sha256"
	"testing"
)

func calcOrderSign(payload []byte) [32]byte {
	var sum [32]byte
	for range 50 {
		sum = sha256.Sum256(payload)
		payload = sum[:]
	}
	return sum
}

func buildDetailResp(payload []byte) [32]byte {
	return calcOrderSign(payload)
}

func BenchmarkBuildDetailResp(b *testing.B) {
	data := []byte("order-1001-detail-payload")
	for b.Loop() {
		_ = buildDetailResp(data)
	}
}
