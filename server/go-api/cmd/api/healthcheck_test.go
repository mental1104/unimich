package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestHealthCheckRequiresActualPing 保证容器探针识别真实 ping，不把普通 200 页面或维护错误当作健康。
func TestHealthCheckRequiresActualPing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		ready  bool
	}{
		{"pong", 200, `{"res":"pong"}`, true}, {"html", 200, `<html></html>`, false},
		{"wrong-service", 200, `{"res":"other"}`, false}, {"unready", 503, `{"res":"pong"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/server/ping" {
					t.Error("Unexpected probe path")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			if (healthCheck(context.Background(), server.URL) == nil) != tc.ready {
				t.Fatal("Unexpected health result")
			}
		})
	}
}

// TestHealthCheckDoesNotFollowRedirects 避免被公开登录页重定向掩盖本地 API 不可用。
func TestHealthCheckDoesNotFollowRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/auth/login", http.StatusFound) }))
	defer server.Close()
	if healthCheck(context.Background(), server.URL) == nil {
		t.Fatal("Redirect accepted as healthy")
	}
}
