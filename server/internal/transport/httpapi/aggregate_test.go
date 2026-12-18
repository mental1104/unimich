package httpapi

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
)

type aggregateRecorder struct{ exploreRecorder }

func (f *aggregateRecorder) SearchAggregate(_ context.Context, owner string, q domain.AggregateQuery) (domain.AggregateTable, error) {
	f.owner = owner
	return domain.AggregateTable{Timezone: q.Timezone, Scope: q.Scope, Columns: q.Metrics}, nil
}
func TestAggregateHTTP(t *testing.T) {
	f := &aggregateRecorder{}
	s := Server{identity: application.NewIdentity(f, nil, nil, nil), search: application.NewSearch(f, nil)}
	r := chi.NewRouter()
	s.exploreRoutes(r)
	for _, tc := range []struct {
		permissions []string
		body        string
		status      int
	}{
		{nil, "{}", 401},
		{[]string{"asset.read"}, "{}", 403},
		{[]string{"asset.statistics"}, "{}", 403},
		{[]string{"asset.read", "asset.statistics"}, `{"visibility":"locked"}`, 400},
		{[]string{"asset.read", "asset.statistics"}, `{"groupBy":["originalPath"]}`, 400},
		{[]string{"asset.read", "asset.statistics"}, `{"groupBy":["year","model","type"]}`, 200},
	} {
		f.permissions = tc.permissions
		req := httptest.NewRequest("POST", "/api/fork/search/aggregate", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		if tc.permissions != nil {
			req.Header.Set("x-api-key", "test")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatal(tc, w.Code, w.Body)
		}
		if tc.status == 200 && (f.owner != "owner" || !strings.Contains(w.Body.String(), "Asia/Shanghai") || w.Header().Get("Cache-Control") != "private, no-store") {
			t.Fatal(w.Body)
		}
	}
}
