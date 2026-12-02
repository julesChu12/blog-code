package main

import "fmt"

type Renamer interface {
	Rename(string)
}

type User struct {
	Name string
}

func (u *User) Rename(name string) {
	u.Name = name
}

func (u User) Speak() string {
	return u.Name
}

type Speaker interface {
	Speak() string
}

func main() {
	u := User{Name: "Alice"}
	var value Speaker = u
	var pointer Speaker = &u

	u.Rename("Bob") // u 可取地址，编译器会自动取地址。
	fmt.Printf("值副本=%s，指针=%s\n", value.Speak(), pointer.Speak())

	var renamer Renamer = &u
	// var renamer Renamer = u // User 的方法集不含 Rename。
	renamer.Rename("Carol")
	fmt.Printf("重命名后=%s\n", pointer.Speak())
}
