package main

import (
	"fmt"
	"strings"
)

func main() {
	s := "Go"
	b := []byte(s)
	b[0] = 'N'
	fmt.Printf("原字符串=%s，修改后的字节切片=%s\n", s, b)

	copied := string(b)
	b[0] = 'G'
	fmt.Printf("转换所得字符串=%s，再次修改后的字节切片=%s\n", copied, b)

	parts := []string{"Go", "语言"}
	var builder strings.Builder
	for _, part := range parts {
		builder.WriteString(part)
	}
	fmt.Println(builder.String())
}
