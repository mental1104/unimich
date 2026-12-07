package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// TestExpressURIParameters 由真实chi匹配后解码，检查编码斜杠/百分号不改变路由，非法UTF-8不进入业务链。
func TestExpressURIParameters(t *testing.T) {
	router := chi.NewRouter()
	router.Use(expressRouteDefaults)
	calls := 0
	router.Get("/api/items/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !expressRouteParameters(w, r) {
			return
		}
		calls++
		_, _ = w.Write([]byte(chi.URLParam(r, "id")))
	})
	for _, item := range []struct {
		path, body string
		status     int
	}{
		{"/api/items/%61bc", "abc", 200},
		{"/api/items/a+b", "a+b", 200},
		{"/api/items/%2F", "/", 200},
		{"/api/items/%252F", "%2F", 200},
		{"/api/items/%25", "%", 200},
		{"/api/ITEMS/%E6%B1%89/", "汉", 200},
		{"/api/items/%C0%AF", "", 400},
		{"/api/items/%ED%A0%80", "", 400},
		{"/api/items/%F0%90%80", "", 400},
	} {
		before := calls
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest("GET", item.path, nil))
		if response.Code != item.status || item.status == 200 && response.Body.String() != item.body {
			t.Errorf("%s status=%d body=%q", item.path, response.Code, response.Body.String())
		}
		if (calls > before) != (item.status == 200) {
			t.Errorf("%s invalid parameter reached business handler", item.path)
		}
	}
}
