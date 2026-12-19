package httpapi

import (
	"context"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"net/http/httptest"
	"testing"
)

type usageRecorder struct {
	ports.TagStore
	owner string
}

func (f *usageRecorder) TagUsage(_ context.Context, owner string) ([]domain.TagUsage, error) {
	f.owner = owner
	return []domain.TagUsage{}, nil
}
func TestTagUsageHTTP(t *testing.T) {
	f := &exploreRecorder{}
	store := &usageRecorder{}
	s := Server{identity: application.NewIdentity(f, nil, nil, nil), tags: application.NewTags(store, nil, nil, nil)}
	r := chi.NewRouter()
	s.tagRoutes(r)
	for _, tc := range []struct {
		permissions []string
		status      int
	}{
		{nil, 401}, {[]string{"asset.read", "asset.statistics"}, 403}, {[]string{"tag.read", "asset.read"}, 403}, {[]string{"tag.read", "asset.statistics"}, 403}, {[]string{"tag.read", "asset.read", "asset.statistics"}, 200},
	} {
		f.permissions = tc.permissions
		req := httptest.NewRequest("GET", "/api/fork/tags/usage", nil)
		if tc.permissions != nil {
			req.Header.Set("x-api-key", "test")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.status || tc.status != 200 && store.owner != "" || tc.status == 200 && (store.owner != "owner" || w.Header().Get("Cache-Control") != "private, no-store") {
			t.Fatal(tc, w.Code, store.owner)
		}
	}
}

func (f *usageRecorder) DiscoverTags(_ context.Context, owner string) (domain.TagDiscovery, error) {
	f.owner = owner
	return domain.TagDiscovery{}, nil
}

func TestDiscoverTagsHTTP(t *testing.T) {
	f := &exploreRecorder{}
	store := &usageRecorder{}
	s := Server{identity: application.NewIdentity(f, nil, nil, nil), tags: application.NewTags(store, nil, nil, nil)}
	r := chi.NewRouter()
	s.tagRoutes(r)
	f.permissions = []string{"tag.read", "asset.read", "asset.statistics", "userPreference.read"}
	for _, status := range []int{403, 200} {
		req := httptest.NewRequest("POST", "/api/fork/tags/discover?owner=other", nil)
		req.Header.Set("x-api-key", "test")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != status || status == 403 && store.owner != "" || status == 200 && (store.owner != "owner" || w.Header().Get("Cache-Control") != "private, no-store") {
			t.Fatal(w.Code, store.owner)
		}
		f.permissions = append(f.permissions, "asset.view")
	}
}
