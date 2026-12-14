package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type exploreRecorder struct {
	ports.IdentityStore
	ports.SearchStore
	calls       int
	permissions []string
	query       *domain.ExploreQuery
	page        domain.SearchPage
	total       int64
	owner       string
}

func (f *exploreRecorder) APIKeyByHash(context.Context, []byte) (domain.APIKey, error) {
	return domain.APIKey{UserID: "owner", Permissions: f.permissions}, nil
}

func (f *exploreRecorder) UserByID(_ context.Context, id string) (domain.User, error) {
	return domain.User{ID: id}, nil
}

func (f *exploreRecorder) SearchCollection(_ context.Context, owner string, q domain.CollectionSearch) (domain.SearchPage, int64, error) {
	f.owner, f.query = owner, q.Explore
	return f.page, f.total, nil
}

func (f *exploreRecorder) ReadServerConfig(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"machineLearning":{"enabled":true,"clip":{"enabled":true,"modelName":"test"}}}`), nil
}
func (f *exploreRecorder) Configure(domain.MachineLearningEndpoints) error { return nil }
func (f *exploreRecorder) EncodeText(context.Context, domain.TextEncodingRequest) (string, error) {
	f.calls++
	return "[1,0]", nil
}

func TestForkExploreHTTP(t *testing.T) {
	const path = "/api/fork/search/explore"
	const id = "ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"
	const after = "99c77c36-f589-4faf-8119-bf9664669b39"
	const covers = `{"mode":"covers","seed":0}`
	const ids = `{"mode":"ids","theme":"portrait","seed":9}`
	f := &exploreRecorder{}
	s := Server{identity: application.NewIdentity(f, nil, nil, nil), search: application.NewSearch(f, nil)}
	router := chi.NewRouter()
	router.Use(jsonBodyGuard)
	s.exploreRoutes(router)
	call := func(body string, status int) string {
		t.Helper()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if f.permissions != nil {
			req.Header.Set("x-api-key", "test")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status || (status == 200 && w.Header().Get("Cache-Control") != "private, no-store") {
			t.Fatalf("%s: want %d got %d %s", body, status, w.Code, w.Body)
		}
		return w.Body.String()
	}
	call(covers, 401)
	f.permissions = []string{"asset.update"}
	call(covers, 403)
	f.permissions = []string{"asset.read"}
	if raw := call(covers, 200); !strings.Contains(raw, `"themesUnavailable":true`) || f.query.Theme != "all" {
		t.Fatal(raw, f.query)
	}
	call(ids, 503)
	call(`{"mode":"page","theme":"snow","seed":1}`, 503)
	call(`{"mode":"page","theme":"all","seed":1}`, 200)
	f.query, f.owner = nil, ""
	info, err := application.NewServerInfo(nil, nil, f, application.ServerEnvironment{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	enc := application.NewTextEmbeddings(t.Context(), nil, f, "explore", false)
	defer enc.Close()
	s.smartSearch = application.NewSmartSearch(s.search, nil, nil, nil, info, enc, nil, f, false, false)
	if sharedRouteEnabled("POST", path) {
		t.Fatal("explore enabled on a shared link")
	}
	req := httptest.NewRequest("POST", path, strings.NewReader(covers))
	if err := s.searchForkExplore(httptest.NewRecorder(), req, domain.Actor{SharedLink: &domain.SharedLink{}}); err == nil {
		t.Fatal("shared link accepted")
	}
	for _, invalid := range []string{
		`{}`, `{"mode":"unexpected","seed":1}`, `{"mode":"covers"}`, `{"mode":"covers","seed":null}`,
		`{"mode":"covers","seed":-1}`, `{"mode":"covers","seed":4294967296}`, `{"mode":"covers","seed":1.5}`,
		`{"mode":"covers","seed":0,"theme":"all"}`, `{"mode":"covers","seed":0,"after":"` + id + `"}`,
		`{"mode":"ids","seed":0,"theme":"all"}`, `{"mode":"ids","seed":0,"theme":"portrait","anchor":"` + id + `"}`,
		`{"mode":"ids","seed":0,"theme":"portrait","after":"` + after + `"}`,
		`{"mode":"page","seed":0}`, `{"mode":"page","seed":1,"theme":"latest"}`,
		`{"mode":"page","seed":1,"theme":"night","anchor":null}`, `{"mode":"page","seed":1,"theme":"all","after":"bad"}`,
		`{"mode":"page","seed":1,"theme":"all","ownerId":"` + id + `"}`,
		`{"mode":"page","seed":1,"theme":"portrait","vectors":["[1]"]}`,
	} {
		call(invalid, 400)
	}
	if f.query != nil || f.owner != "" {
		t.Fatal("invalid requests reached the store")
	}
	f.page.ExploreThemes = map[string]domain.ExploreTheme{"all": {Total: 1200, IDs: []string{id}}, "night": {}}
	var home struct {
		Themes map[string]domain.ExploreTheme `json:"themes"`
	}
	if err := json.Unmarshal([]byte(call(covers, 200)), &home); err != nil ||
		f.owner != "owner" || f.query == nil || f.query.Mode != "covers" || f.query.Seed != 0 || f.query.Theme != "" ||
		len(home.Themes) != 2 || home.Themes["all"].Total != 1200 ||
		!slices.Equal(home.Themes["all"].IDs, []string{id}) || home.Themes["night"].IDs == nil {
		t.Fatal(err, f.query, home)
	}
	f.page = domain.SearchPage{ExploreIDs: []string{id, after}}
	f.total = 2
	var hits struct {
		IDs   []string `json:"ids"`
		Total int      `json:"total"`
	}
	if err := json.Unmarshal([]byte(call(ids, 200)), &hits); err != nil ||
		f.query.Mode != "ids" || f.query.Theme != "portrait" || f.query.Seed != 9 ||
		hits.Total != 2 || !slices.Equal(hits.IDs, []string{id, after}) {
		t.Fatal(err, f.query, hits)
	}
	f.page = domain.SearchPage{Items: []domain.AssetDetail{{ID: id, OwnerID: "owner", Type: "IMAGE", Favorite: true}}, HasNext: true, ExploreNext: id}
	f.total = 800
	for _, theme := range []string{"all", "night", "portrait", "mountains", "snow", "water", "plants", "animals", "architecture", "food"} {
		raw := call(`{"mode":"page","theme":"`+theme+`","seed":4294967295,"anchor":"`+strings.ToUpper(id)+`","after":"`+after+`"}`, 200)
		q := f.query
		if q.Mode != "page" || q.Theme != theme || q.Seed != 4294967295 || q.After != after || q.Anchor != id || (theme == "all") != (len(q.Vectors) == 0) || f.calls != 21 {
			t.Fatal(q)
		}
		var page struct {
			Items []struct {
				ID       string `json:"id"`
				Favorite bool   `json:"isFavorite"`
			} `json:"items"`
			Total   int    `json:"total"`
			HasNext bool   `json:"hasNext"`
			Next    string `json:"next"`
		}
		if err := json.Unmarshal([]byte(raw), &page); err != nil ||
			page.Total != 800 || !page.HasNext || page.Next != id ||
			len(page.Items) != 1 || page.Items[0].ID != id || !page.Items[0].Favorite {
			t.Fatal(err, raw)
		}
	}
	f.page = domain.SearchPage{}
	f.total = 0
	for _, tc := range []struct{ body, empty string }{{covers, `"themes":{}`}, {ids, `"ids":[]`}, {`{"mode":"page","theme":"all","seed":1}`, `"items":[]`}} {
		raw := call(tc.body, 200)
		if !strings.Contains(raw, tc.empty) || strings.Contains(raw, `"next"`) {
			t.Fatal(raw)
		}
	}
}
