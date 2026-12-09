// 第 ① 站：基准测试常见失真与对比（Go 1.25+）
// 运行对比示例：
//   cd examples/go && go test -run=^$ -bench=BenchmarkFormatOrderLabel -benchmem -count=5 ./diagnostics
//   cd examples/go && go test -run=^$ -bench=BenchmarkSumOrder -benchmem ./diagnostics
//   cd examples/go && go test -run=^$ -bench=BenchmarkCalcDiscount -benchmem ./diagnostics
//   cd examples/go && go test -run=^$ -bench=BenchmarkSortOrders -benchmem ./diagnostics
package diagnostics

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
)

type Order struct {
	ID     int
	Amount int
	Tag    string
}

func formatOrderLabel(o Order) string {
	return fmt.Sprintf("order-%d:%d", o.ID, o.Amount)
}

func mockOrders(n int) []Order {
	orders := make([]Order, n)
	for i := range n {
		orders[i] = Order{
			ID:     i + 1,
			Amount: (i + 1) * 10,
			Tag:    "tag-" + strconv.Itoa(i),
		}
	}
	return orders
}

func sumOrderAmount(orders []Order) int {
	total := 0
	for _, o := range orders {
		total += o.Amount
	}
	return total
}

func BenchmarkFormatOrderLabel(b *testing.B) {
	o := Order{ID: 1001, Amount: 299}
	for b.Loop() {
		_ = formatOrderLabel(o)
	}
}

func formatOrderLabelFast(o Order) string {
	var buf [32]byte
	b := buf[:0]
	b = append(b, "order-"...)
	b = strconv.AppendInt(b, int64(o.ID), 10)
	b = append(b, ':')
	b = strconv.AppendInt(b, int64(o.Amount), 10)
	return string(b)
}

func BenchmarkFormatOrderLabelFast(b *testing.B) {
	o := Order{ID: 1001, Amount: 299}
	for b.Loop() {
		_ = formatOrderLabelFast(o)
	}
}

func BenchmarkSumOrderNoReset(b *testing.B) {
	orders := mockOrders(200_000)
	for i := 0; i < b.N; i++ {
		_ = sumOrderAmount(orders)
	}
}

func BenchmarkSumOrderReset(b *testing.B) {
	orders := mockOrders(200_000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = sumOrderAmount(orders)
	}
}

func BenchmarkSumOrderLoop(b *testing.B) {
	orders := mockOrders(200_000)
	for b.Loop() {
		_ = sumOrderAmount(orders)
	}
}

func calcDiscount(amount, level int) int {
	total := amount
	for i := range 20 {
		total = (total*97 + i + level) % 10000
	}
	return total
}

var benchSink int

func BenchmarkCalcDiscountDropped(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = calcDiscount(1000, i)
	}
}

func BenchmarkCalcDiscountSink(b *testing.B) {
	var r int
	for i := 0; i < b.N; i++ {
		r = calcDiscount(1000, i)
	}
	benchSink = r
}

func BenchmarkCalcDiscountLoop(b *testing.B) {
	i := 0
	for b.Loop() {
		_ = calcDiscount(1000, i)
		i++
	}
}

func sortOrders(orders []Order) {
	slices.SortFunc(orders, func(a, b Order) int {
		return b.Amount - a.Amount
	})
}

// BenchmarkSortOrders 演示“被测函数会原地修改输入切片”时的处理方式：
// 循环外准备一份永远不动的乱序母版 template，每轮暂停计时并 copy 回 buf 后再排序。
func BenchmarkSortOrders(b *testing.B) {
	template := mockOrders(1_000)
	for i := range template {
		// 故意打乱金额顺序，避免母版原本就是有序的
		template[i].Amount = (i * 37) % 1000
	}
	buf := make([]Order, len(template))

	for b.Loop() {
		b.StopTimer()       // 暂停计时和内存统计
		copy(buf, template) // 把母版恢复到工作切片 buf，复用底层数组不产生新分配
		b.StartTimer()      // 恢复计时：只测排序本身

		sortOrders(buf)
	}
}
