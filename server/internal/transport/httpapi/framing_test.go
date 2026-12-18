package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

const (
	framingA = "00000000-0000-4000-8000-000000000001"
	framingB = "00000000-0000-4000-8000-000000000002"
	framingC = "00000000-0000-4000-8000-000000000003"
)

type framingFixture struct {
	gear  *ports.Gear
	admin bool
	ports.IdentityStore
	permissions []string
	saves       []ports.FramingCorrection
	batches     int
	indexReads  int
	indexDown   bool
	query       ports.FramingQuery
	reviewQuery ports.ReviewQuery
	choices     []*ports.ReviewChoice
}

func (f *framingFixture) APIKeyByHash(context.Context, []byte) (domain.APIKey, error) {
	return domain.APIKey{UserID: "owner", Permissions: f.permissions}, nil
}
func (f *framingFixture) UserByID(_ context.Context, owner string) (domain.User, error) {
	return domain.User{ID: owner, IsAdmin: f.admin}, nil
}
func (f *framingFixture) FramingVersions(_ context.Context, owner string, _ []string) (map[string]string, error) {
	f.batches++
	if owner != "owner" {
		return nil, ports.ErrNotFound
	}
	return map[string]string{framingA: "v2", framingC: "v1"}, nil
}
func (f *framingFixture) Candidates(_ context.Context, owner string, q ports.FramingQuery, take int) ([]ports.FramingEntry, error) {
	f.query = q
	if owner != "owner" || take != q.Limit*3+1 {
		return nil, ports.ErrNotFound
	}
	rows := []ports.FramingEntry{{ID: framingA, Version: "v1"}, {ID: framingB, Version: "v1"}, {ID: framingC, Version: "v1"}, {ID: framingA, Version: "v2"}}
	if q.Offset >= len(rows) {
		return nil, nil
	}
	return rows[q.Offset:], nil
}
func (f *framingFixture) Read(_ context.Context, owner, id, version string) (ports.FramingEntry, error) {
	if owner != "owner" {
		return ports.FramingEntry{}, ports.ErrNotFound
	}
	return ports.FramingEntry{ID: id, Version: version}, nil
}
func (f *framingFixture) ReadBatch(_ context.Context, owner string, keys []ports.FramingKey) ([]ports.FramingEntry, error) {
	f.indexReads++
	if owner != "owner" || f.indexDown {
		return nil, ports.ErrNotFound
	}
	out := make([]ports.FramingEntry, 0, len(keys))
	for _, key := range keys {
		out = append(out, ports.FramingEntry{ID: key.ID, Version: key.Version})
	}
	return out, nil
}
func (f *framingFixture) Save(_ context.Context, owner, id, version string, c ports.FramingCorrection) error {
	if owner != "owner" || id != framingA || version != "v2" {
		return ports.ErrNotFound
	}
	f.saves = append(f.saves, c)
	return nil
}

func framingTestServer(t *testing.T, path string) (*framingFixture, *Server, func(string, string, string, int) string) {
	t.Helper()
	f := &framingFixture{}
	s := Server{framing: application.NewFraming(f, f), identity: application.NewIdentity(f, nil, nil, nil)}
	router := chi.NewRouter()
	router.Use(jsonBodyGuard)
	s.framingRoutes(router)
	call := func(method, suffix, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path+suffix, strings.NewReader(body))
		if f.permissions != nil {
			r.Header.Set("x-api-key", "synthetic-test")
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		router.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s expected %d got %d %s", method, suffix, want, w.Code, w.Body.String())
		}
		if w.Code == http.StatusOK && w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("unsafe cache")
		}
		return w.Body.String()
	}
	return f, &s, call
}

func TestFramingHTTP(t *testing.T) {
	const path = "/api/fork/framing"
	const single = "/" + framingA
	f, s, call := framingTestServer(t, path)
	call("GET", "?topic=snow", "", 401)
	call("GET", single, "", 401)
	call("PUT", single, `{"topic":"snow","label":"yes"}`, 401)
	f.permissions = []string{"asset.read"}
	call("PUT", single, `{"topic":"snow","label":"yes"}`, 403)
	f.permissions = []string{"asset.update"}
	call("PUT", single, `{"topic":"snow","label":"yes"}`, 403)
	call("GET", single, "", 403)
	f.permissions = []string{"asset.read", "asset.update"}
	for _, query := range []string{"", "?topic=bad", "?topic=snow&mode=bad", "?topic=snow&limit=0", "?topic=snow&offset=-1", "?topic=portrait&limit=101", "?topic=portrait&offset=1000001", "?topic=snow&limit=5.1"} {
		call("GET", query, "", 400)
	}
	call("GET", "?topic=snow", "", 200)
	if f.query.Mode != "featured" || f.query.Limit != 48 || f.query.Offset != 0 || f.batches != 1 {
		t.Fatalf("query %+v batches %d", f.query, f.batches)
	}
	for i, url := range []string{"?topic=portrait&mode=review&limit=1", "?topic=portrait&mode=review&limit=1&offset=3"} {
		var page ports.FramingPage
		raw := call("GET", url, "", 200)
		if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Items) != 1 || page.Items[0].ID != []string{framingC, framingA}[i] || i == 0 && (page.NextOffset == nil || *page.NextOffset != 3) || i == 1 && page.NextOffset != nil {
			t.Fatalf("pagination %s", raw)
		}
	}
	call("GET", "/invalid", "", 400)
	call("GET", "/"+framingB, "", 404)
	call("PUT", "/"+framingB, `{"topic":"snow","label":"yes"}`, 404)
	call("PUT", single, `{"topic":"snow","label":"yes","version":"v1"}`, 409)
	for _, body := range []string{`{}`, `{"topic":"snow"}`, `{"topic":"snow","label":null}`, `{"topic":"snow","label":"invalid"}`, `{"topic":"snow","manual":{"x":0}}`, `{"topic":"snow","manual":{"x":0,"y":2}}`, `{"topic":"snow","manual":{"x":-1,"y":0}}`, `{"topic":"snow","manual":{"x":null,"y":0}}`, `{"topic":"sky","manual":null}`} {
		call("PUT", single, body, 400)
	}
	if len(f.saves) != 0 {
		t.Fatal("invalid write")
	}
	if v := call("GET", single, "", 200); !strings.Contains(v, `"version":"v2"`) {
		t.Fatal(v)
	}
	call("PUT", single, `{"topic":"portrait","label":"example","manual":{"x":1,"y":0},"version":"v2"}`, 200)
	call("PUT", single, `{"topic":"snow","label":"reset"}`, 200)
	call("PUT", single, `{"topic":"snow","manual":null}`, 200)
	if len(f.saves) != 3 || f.saves[0].Label != "example" || f.saves[0].Manual == nil || f.saves[0].Manual.X != 1 || f.saves[1].ManualSet || !f.saves[2].ManualSet || f.saves[2].Manual != nil {
		t.Fatalf("writes %+v", f.saves)
	}
	if sharedRouteEnabled("GET", path) || sharedRouteEnabled("GET", path+"/{id}") || sharedRouteEnabled("PUT", path+"/{id}") {
		t.Fatal("shared link allowed")
	}
	for _, actor := range []domain.Actor{{}, {SharedLink: &domain.SharedLink{}, User: domain.User{ID: "owner"}}} {
		if _, err := s.framing.Photo(t.Context(), actor, framingA, nil); err == nil {
			t.Fatal("non-owner read")
		}
		if _, err := s.framing.List(t.Context(), actor, ports.FramingQuery{Topic: "snow", Mode: "all", Limit: 2}); err == nil {
			t.Fatal("non-owner list")
		}
	}
}

func TestFramingBatchHTTP(t *testing.T) {
	const path = "/api/fork/framing"
	f, s, call := framingTestServer(t, path)
	body := func(ids ...string) string {
		t.Helper()
		b, err := json.Marshal(map[string][]string{"ids": ids})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	input := body(framingC, framingB, framingA)
	call("POST", "/batch", input, 401)
	f.permissions = []string{"asset.update"}
	call("POST", "/batch", input, 403)
	f.permissions = []string{"asset.read"}
	if sharedRouteEnabled("POST", path+"/batch") {
		t.Fatal("shared link allowed")
	}
	actor := domain.Actor{User: domain.User{ID: "owner"}, SharedLink: &domain.SharedLink{}}
	if _, err := s.framing.Batch(t.Context(), actor, []string{framingA}); err == nil {
		t.Fatal("shared batch")
	}
	ids := make([]string, 201)
	for i := range ids {
		ids[i] = fmt.Sprintf("aaaaaaaa-0000-4000-8000-%012d", i)
	}
	for _, invalid := range []string{`{}`, `{"ids":[]}`, body("invalid"), body(ids[0], strings.ToUpper(ids[0])), body(ids...)} {
		call("POST", "/batch", invalid, 400)
	}
	if f.batches != 0 || f.indexReads != 0 {
		t.Fatal("invalid request reached data layer")
	}
	raw := call("POST", "/batch", input, 200)
	var batch struct {
		Items []ports.FramingEntry `json:"items"`
	}
	if err := json.Unmarshal([]byte(raw), &batch); err != nil || len(batch.Items) != 2 ||
		batch.Items[0].ID != framingC || batch.Items[0].Version != "v1" ||
		batch.Items[1].ID != framingA || batch.Items[1].Version != "v2" || f.batches != 1 || f.indexReads != 1 {
		t.Fatalf("unexpected batch %s (%d, %d)", raw, f.batches, f.indexReads)
	}
	raw = call("POST", "/batch", body(ids[:200]...), 200)
	if !strings.Contains(raw, `"items":[]`) || f.indexReads != 1 || len(f.saves) != 0 {
		t.Fatalf("unavailable assets %s", raw)
	}
	f.indexDown = true
	call("POST", "/batch", input, 503)
}

func (f *framingFixture) PhotographyProgress(context.Context) ports.PhotographyProgress {
	return ports.PhotographyProgress{Available: true, Total: 8, Completed: 3}
}

func TestPhotographyProgressAuth(t *testing.T) {
	f := &framingFixture{permissions: []string{"queue.read"}}
	s := Server{framing: application.NewFraming(f, f), identity: application.NewIdentity(f, nil, nil, nil)}
	router := chi.NewRouter()
	s.framingRoutes(router)
	for _, tc := range []struct {
		key  bool
		code int
	}{{false, 401}, {true, 403}, {true, 200}} {
		req := httptest.NewRequest("GET", "/api/admin/fork/photography-progress", nil)
		f.admin = tc.code == 200
		if tc.key {
			req.Header.Set("x-api-key", "synthetic-test")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if tc.code == 200 && (!strings.Contains(w.Body.String(), `"completed":3`) || !strings.Contains(w.Header().Get("Cache-Control"), "no-store")) {
			t.Fatal("bad progress response")
		}
		if w.Code != tc.code {
			t.Fatalf("expected %d got %d", tc.code, w.Code)
		}
	}
}

func TestVideoSpeechAuth(t *testing.T) {
	f := &framingFixture{permissions: []string{"queue.read"}}
	s := Server{framing: application.NewFraming(f, f), identity: application.NewIdentity(f, nil, nil, nil)}
	router := chi.NewRouter()
	s.framingRoutes(router)
	for _, tc := range []struct {
		key  bool
		code int
	}{{false, 401}, {true, 403}, {true, 503}} {
		req := httptest.NewRequest("GET", "/api/admin/fork/video-speech", nil)
		f.admin = tc.code == 503
		if tc.key {
			req.Header.Set("x-api-key", "synthetic-test")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if tc.code == 503 && (strings.Contains(w.Body.String(), "path") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store")) {
			t.Fatal("bad progress response")
		}
		if w.Code != tc.code {
			t.Fatalf("expected %d got %d", tc.code, w.Code)
		}
	}
}
