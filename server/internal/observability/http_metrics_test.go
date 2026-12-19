package observability

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestMonitoredHTTP(t *testing.T) {
	token := strings.Repeat("x", 32)
	file := t.TempDir() + "/token"
	if err := os.WriteFile(file, []byte(token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Use(RouteTemplate)
	router.Get("/api/items/{id}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) })
	router.Get("/api/sync/stream", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	h := MonitoredHTTP(router, file, nil)
	call := func(method, path, auth string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+auth)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("got %d want %d", w.Code, status)
		}
		return w.Body.String()
	}
	call("GET", "/metrics", "", 401)
	call("GET", "/metrics", token+"x", 401)
	call("POST", "/metrics", token, 405)
	call("GET", "/api/items/private-id?q=private-term", "", 503)
	call("GET", "/api/items/another-id", "", 503)
	call("GET", "/api/sync/stream", "", 200)
	call("CUSTOM", "/api/private-missing", "", 405)
	body := call("GET", "/metrics", token, 200)
	for _, want := range []string{`unimich_http_request_duration_seconds_count{kind="api",method="GET",route="/api/items/{id}"} 2`, `result="5xx",route="/api/items/{id}"} 2`, `kind="stream"`, `method="OTHER"`, `le="60"`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, bad := range []string{"private-", "another-id", "CUSTOM", "/metrics", token} {
		if strings.Contains(body, bad) {
			t.Fatal("unexpected metric label")
		}
	}
	for _, f := range []string{"", file + ".missing"} {
		h = MonitoredHTTP(router, f, nil)
		call("GET", "/metrics", token, 404)
	}
}
