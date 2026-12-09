package machinelearning

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestWorkerInvalidHealthTimeout 的 t 验证非法 Node 超时不发请求，且后续有效配置仍能恢复真实健康状态。
func TestWorkerInvalidHealthTimeout(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/base/ping" {
			t.Errorf("Unexpected ping: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	encoder := NewTextEncoder(context.Background(), nil)
	defer encoder.Close()
	endpoint := server.URL + "/base/"
	encoder.setHealthy(endpoint, true)
	encoder.check(context.Background(), endpoint, -time.Millisecond)
	encoder.mu.RLock()
	healthy, seen := encoder.healthy[endpoint]
	encoder.mu.RUnlock()
	if !seen || healthy || calls.Load() != 0 {
		t.Fatalf("Invalid timeout issued HTTP or retained health: %v %v %d", seen, healthy, calls.Load())
	}
	encoder.check(context.Background(), endpoint, time.Second)
	encoder.mu.RLock()
	healthy = encoder.healthy[endpoint]
	encoder.mu.RUnlock()
	if !healthy || calls.Load() != 1 {
		t.Fatalf("Health did not recover: %v %d", healthy, calls.Load())
	}
}
