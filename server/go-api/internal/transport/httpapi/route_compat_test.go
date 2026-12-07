package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// TestExpressRouteDefaults 通过真正chi分派核对参数、权限链和不存在路径，而非只测试字符串转换。
func TestExpressRouteDefaults(t *testing.T) {
	router := chi.NewRouter()
	router.Use(expressRouteDefaults)
	router.Use(middleware.GetHead)
	calls := 0
	router.With(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; next.ServeHTTP(w, r) })
	}).Get("/api/assets/{id}/original", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(chi.URLParam(r, "id"))) })
	router.Get("/api/assets/special/original", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("fixed")) })
	for _, item := range []struct {
		path, body string
		status     int
		auth       bool
	}{
		{"/api/ASSETS/ABCdef/original/", "ABCdef", 200, true},
		{"/api/ASSETS/SPECIAL/ORIGINAL", "fixed", 200, false},
		{"/api/assets/SPECIAL/original", "fixed", 200, false},
		{"/api/assets/ABCdef/original//", "", 404, false},
		{"/api//assets/ABCdef/original", "", 404, false},
		{"/api/as%73ets/ABCdef/original", "", 404, false},
	} {
		before := calls
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest("GET", item.path, nil))
		if response.Code != item.status {
			t.Errorf("%s status=%d", item.path, response.Code)
		}
		if item.status == 200 && response.Body.String() != item.body {
			t.Errorf("%s parameter=%q", item.path, response.Body.String())
		}
		if (calls > before) != item.auth {
			t.Errorf("%s middleware bypass/misroute", item.path)
		}
	}
}
