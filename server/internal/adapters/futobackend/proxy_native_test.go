//go:build restic_proxy_runtime

package futobackend

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestNativeResticProxyHTTP 使用必须显式提供的冻结原生工具，经真实HTTP提供方获取URL并转发Restic请求。
// 构建标签使默认单测不依赖工具；启用此专项后缺少工具直接失败，不以skip伪装通过。
func TestNativeResticProxyHTTP(t *testing.T) {
	binary := os.Getenv("UNIMICH_RESTIC_PROXY_BINARY")
	if binary == "" {
		t.Fatal("UNIMICH_RESTIC_PROXY_BINARY is required")
	}
	var mu sync.Mutex
	providerCalls, objectCalls := 0, 0
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		objectCalls++
		if r.Method != "GET" || r.URL.Path != "/store/config" {
			t.Errorf("unexpected object request: %s %s", r.Method, r.URL.Path)
		}
		user, password, valid := r.BasicAuth()
		// 冻结代理将存储用户名规范为 restic，密码取提供方签发的JWT，而非调用端access token。
		if !valid || user != "restic" || password != "e30.eyJleHAiOjQxMDI0NDQ4MDB9.c3ludGhldGlj" {
			t.Error("generated storage credential not forwarded")
		}
		_, _ = io.WriteString(w, "synthetic1970 encrypted config")
	}))
	defer store.Close()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		providerCalls++
		if r.Method != "POST" || r.URL.Path != "/api/repository/19701970-1970-4970-8970-197019701970/restic" || r.Header.Get("Cookie") != "yucca-access-token=token1970" {
			t.Errorf("unexpected provider request: %s %s cookie-valid=%t", r.Method, r.URL.Path, r.Header.Get("Cookie") == "yucca-access-token=token1970")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"url":"rest:`+strings.Replace(store.URL, "http://", "http://store1970:e30.eyJleHAiOjQxMDI0NDQ4MDB9.c3ludGhldGlj@", 1)+`/store"}`)
	}))
	defer provider.Close()
	pool := newResticProxyPool(context.Background(), binary)
	defer pool.close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	endpoint, err := pool.endpoint(ctx, provider.URL+"/api", "19701970-1970-4970-8970-197019701970", "token1970")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	for range 2 {
		request, err := http.NewRequestWithContext(ctx, "GET", strings.TrimPrefix(endpoint, "rest:")+"/config", nil)
		if err != nil {
			t.Fatal("invalid proxy URL")
		}
		request.Header.Set("Accept", "application/vnd.x.restic.rest.v2")
		response, err := client.Do(request)
		if err != nil {
			t.Fatal("native proxy transfer failed")
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil || response.StatusCode != 200 || string(body) != "synthetic1970 encrypted config" {
			t.Fatalf("native proxy response mismatch: status=%d body=%q", response.StatusCode, body)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if providerCalls < 1 || objectCalls != 2 {
		t.Fatalf("native protocol not observed: provider=%d objects=%d", providerCalls, objectCalls)
	}
	t.Logf("native protocol observed: provider=%d objects=%d", providerCalls, objectCalls)
}
