package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPostWithoutKeyIsSentOnce(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer srv.Close()
	status, _, _, err := doWithRetry(context.Background(), srv.Client(), nil,
		newRequest(http.MethodPost, srv.URL, strings.NewReader("order")), 3, 0, 0)
	if err == nil || status != http.StatusGatewayTimeout || hits.Load() != 1 {
		t.Fatalf("status=%d hits=%d err=%v", status, hits.Load(), err)
	}
}

func TestOversizedSuccessIsRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("x", maxResponseBytes+1)))
	}))
	defer srv.Close()
	_, body, attempts, err := doWithRetry(context.Background(), srv.Client(), nil,
		newRequest(http.MethodGet, srv.URL, nil), 3, 0, 0)
	if !errors.Is(err, errResponseTooLarge) || body != nil || attempts != 1 {
		t.Fatalf("bytes=%d attempts=%d err=%v", len(body), attempts, err)
	}
}
