package main

import (
	"errors"
	"testing"
	"time"
)

func TestLateSuccessCannotEndCooldown(t *testing.T) {
	cb := newCircuitBreaker(1, time.Hour)
	started, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		cb.execute(func() error {
			close(started)
			<-finish
			return nil
		})
	}()
	<-started
	cb.execute(func() error { return errors.New("downstream unavailable") })
	close(finish)
	<-done
	if err := cb.execute(func() error { return nil }); !errors.Is(err, errCircuitOpen) {
		t.Fatalf("旧请求提前结束冷却，got %v", err)
	}
}
