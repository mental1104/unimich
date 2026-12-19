package observability

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type httpMetrics struct {
	duration *prometheus.HistogramVec
	requests *prometheus.CounterVec
}

// MonitoredHTTP 使用独立注册表，不导出进程、请求参数或账号。未配置时保持原 Web 路由。
func MonitoredHTTP(next http.Handler, tokenFile string, pool *pgxpool.Pool) http.Handler {
	if tokenFile == "" {
		return HTTP(next)
	}
	raw, err := os.ReadFile(tokenFile)
	token := strings.TrimSpace(string(raw))
	if err != nil || len(token) < 32 {
		slog.Error("HTTP metrics disabled: invalid token file")
		return HTTP(next)
	}
	registry := prometheus.NewRegistry()
	m := &httpMetrics{
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "unimich_http_request_duration_seconds", Help: "API handler duration including response writes.",
			Buckets: []float64{.005, .01, .025, .05, .1, .2, .3, .4, .5, .75, 1, 2, 3, 5, 10, 20, 30, 45, 60, 90, 120},
		}, []string{"method", "route", "kind"}),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "unimich_http_requests_total", Help: "API requests by response class or interrupted outcome."}, []string{"method", "route", "kind", "result"}),
	}
	registry.MustRegister(m.duration, m.requests)
	if pool != nil {
		registry.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{Name: "unimich_db_pool_wait_seconds_total", Help: "Time waiting for successful acquisitions when no database connection was idle."}, func() float64 { return pool.Stat().EmptyAcquireWaitTime().Seconds() }),
			prometheus.NewCounterFunc(prometheus.CounterOpts{Name: "unimich_db_pool_waits_total", Help: "Successful acquisitions that waited for a database connection."}, func() float64 { return float64(pool.Stat().EmptyAcquireCount()) }),
			prometheus.NewCounterFunc(prometheus.CounterOpts{Name: "unimich_db_pool_canceled_total", Help: "Canceled database connection acquisitions."}, func() float64 { return float64(pool.Stat().CanceledAcquireCount()) }))
	}
	api := observeHTTP(next, m)
	scrape := promhttp.HandlerFor(registry, promhttp.HandlerOpts{MaxRequestsInFlight: 2})
	expected := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/metrics" {
			api.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), expected) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		scrape.ServeHTTP(w, r)
	})
}

func (m *httpMetrics) observe(method, route string, status int, elapsed time.Duration, stream bool, outcome string) {
	// 方法可由客户端任意指定。路径仅使用 Chi 模板及固定的未匹配、升级连接标记。
	switch method {
	case "GET", "HEAD", "POST", "PUT", "DELETE", "PATCH", "OPTIONS":
	default:
		method = "OTHER"
	}
	kind := "api"
	if stream {
		kind = "stream"
	}
	result := outcome
	if result == "" {
		if status >= 100 && status < 600 {
			result = string(rune('0'+status/100)) + "xx"
		} else {
			result = "other"
		}
	}
	m.requests.WithLabelValues(method, route, kind, result).Inc()
	m.duration.WithLabelValues(method, route, kind).Observe(elapsed.Seconds())
}
