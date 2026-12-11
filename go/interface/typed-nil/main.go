package main

import "fmt"

type MyError struct{}

func (*MyError) Error() string {
	return "work failed"
}

func doWork() error {
	var err *MyError
	return err
}

func main() {
	err := doWork()
	fmt.Printf("动态类型=%T，接口为 nil=%t\n", err, err == nil)

	p, ok := err.(*MyError)
	fmt.Printf("断言成功=%t，指针为 nil=%t\n", ok, p == nil)
}
