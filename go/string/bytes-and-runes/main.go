package main

import (
	"fmt"
	"unicode/utf8"
)

func main() {
	s := "Go语言"
	fmt.Printf("字节数=%d，rune 数=%d\n", len(s), utf8.RuneCountInString(s))
	for offset, r := range s {
		fmt.Printf("%d %c\n", offset, r)
	}

	s = "A中B"
	fmt.Printf("完整切片=%t，截断切片=%t\n", utf8.ValidString(s[1:4]), utf8.ValidString(s[1:2]))
}
