package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type suggestionRecorder struct {
	ports.SearchStore
	ports.SearchPresetStore
	query           domain.CollectionSearch
	requester, seed string
}

const suggestionID = "56000000-0000-4000-8000-000000000001"

func (s *suggestionRecorder) SearchCollection(_ context.Context, owner string, q domain.CollectionSearch) (domain.SearchPage, int64, error) {
	s.requester, s.query = owner, q
	item := domain.PendingSuggestion{ID: suggestionID, FileCreatedAt: time.Unix(1, 123456000).UTC(), Type: "IMAGE", OriginalPath: "/example/a.jpg", OriginalFileName: "a.jpg"}
	return domain.SearchPage{Suggestions: []domain.PendingSuggestion{item}, HasNext: q.Page == 1, AlbumDays: []domain.PendingAlbumDay{}, AlbumsTruncated: q.Page == 1}, 0, nil
}

func (s *suggestionRecorder) SuggestPrefixes(_ context.Context, owner, preset string, ids []string) ([]domain.PrefixSuggestion, error) {
	s.requester, s.seed = owner, preset
	return []domain.PrefixSuggestion{{ID: ids[0], PresetID: preset, Score: .81, Margin: .05}}, nil
}

func TestCollectionSuggestionRequests(t *testing.T) {
	store := &suggestionRecorder{}
	s := &Server{search: application.NewSearch(store, nil), identity: &application.Identity{}}
	actor := domain.Actor{User: domain.User{ID: "owner"}, Session: &domain.Session{}}
	call := func(actor domain.Actor, body string) (string, error) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/fork/search/collection", strings.NewReader(body))
		w := httptest.NewRecorder()
		err := s.searchCollection(w, r, actor)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Header())
		}
		return w.Body.String(), err
	}
	const first = `{"mode":"suggestions","page":1,"rules":[{"isFavorite":true}],"excludedIds":["` + suggestionID + `"]}`
	body, err := call(actor, first)
	if err != nil || store.requester != "owner" || len(store.query.Legacy) != 1 || len(store.query.ExcludedIDs) != 1 || store.query.SuggestionAfter != nil {
		t.Fatal(store, err)
	}
	var data struct {
		NextCursor               string
		HasNext, AlbumsTruncated bool
		Items                    []domain.PendingSuggestion
	}
	if err = json.Unmarshal([]byte(body), &data); err != nil || !data.HasNext || !data.AlbumsTruncated || len(data.Items) != 1 || data.Items[0].OriginalFileName != "a.jpg" || strings.Contains(body, "ownerId") || strings.Contains(body, "total") {
		t.Fatal(body, err)
	}
	body, err = call(actor, `{"mode":"suggestions","page":2,"cursor":"`+data.NextCursor+`"}`)
	if err != nil || store.query.SuggestionAfter == nil || store.query.SuggestionAfter.ID != suggestionID || store.query.SuggestionAfter.TakenAt.Nanosecond() != 123456000 || strings.Contains(body, "nextCursor") {
		t.Fatal(body, store.query.SuggestionAfter, err)
	}
	for _, bad := range []string{
		`{"mode":"suggestions","page":1,"albumIds":["` + suggestionID + `"]}`,
		`{"mode":"suggestions","page":1,"cursor":"` + data.NextCursor + `"}`,
		`{"mode":"suggestions","page":2}`, `{"mode":"suggestions","page":2,"cursor":"bad"}`,
		`{"mode":"page","page":2,"cursor":"` + data.NextCursor + `"}`,
		`{"mode":"suggestions","page":1,"shuffleSeed":3}`,
	} {
		if _, err = call(actor, bad); err == nil {
			t.Fatal(bad)
		}
	}
	for _, denied := range []domain.Actor{{Key: &domain.APIKey{Permissions: []string{"asset.read"}}}, {SharedLink: &domain.SharedLink{}}} {
		if _, err = call(denied, first); err == nil {
			t.Fatal("collection authorized")
		}
	}
}

func TestSuggestPrefixes(t *testing.T) {
	store := &suggestionRecorder{}
	s := &Server{presets: application.NewSearchPresets(store)}
	actor := domain.Actor{User: domain.User{ID: "owner"}, Session: &domain.Session{}}
	call := func(actor domain.Actor, seed string, ids []string) (string, error) {
		t.Helper()
		payload, err := json.Marshal(map[string]any{"presetId": seed, "assetIds": ids})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/api/fork/search/suggest-prefixes", strings.NewReader(string(payload)))
		w := httptest.NewRecorder()
		err = s.suggestPrefixes(w, r, actor)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Header())
		}
		return w.Body.String(), err
	}
	ids := make([]string, 201)
	for i := range ids {
		ids[i] = suggestionID
	}
	if body, err := call(actor, suggestionID, ids[:200]); err != nil || !strings.Contains(body, `"margin":0.05`) || store.requester != "owner" || store.seed != suggestionID {
		t.Fatal(body, err)
	}
	for _, bad := range [][]string{nil, {}, {"not-an-id"}, ids} {
		if _, err := call(actor, suggestionID, bad); err == nil {
			t.Fatal("invalid ids", len(bad))
		}
	}
	if _, err := call(actor, "bad", ids[:1]); err == nil {
		t.Fatal("invalid preset")
	}
	for _, denied := range []domain.Actor{{}, {Key: &domain.APIKey{Permissions: []string{"all"}}}, {SharedLink: &domain.SharedLink{}}} {
		if _, err := call(denied, suggestionID, ids[:1]); err == nil {
			t.Fatal("login session required")
		}
	}
}

func (s *suggestionRecorder) CorrectPending(_ context.Context, owner, preset string, c domain.PendingCorrection) (domain.PendingPlan, error) {
	s.requester, s.seed = owner, preset
	return domain.PendingPlan{From: "/inbox/p.jpg", To: "/library/p.jpg", Proof: strings.Repeat("a", 64), Applied: c.Confirm != ""}, nil
}

func TestPendingCorrectionRequest(t *testing.T) {
	store := &suggestionRecorder{}
	s := &Server{presets: application.NewSearchPresets(store)}
	actor := domain.Actor{User: domain.User{ID: "owner", IsAdmin: true}, Session: &domain.Session{}}
	call := func(id, body string) (domain.PendingPlan, error) {
		t.Helper()
		route := chi.NewRouteContext()
		route.URLParams.Add("id", id)
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, route))
		w := httptest.NewRecorder()
		err := s.correctPending(w, req, actor)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Header())
		}
		var plan domain.PendingPlan
		if err == nil {
			if e := json.Unmarshal(w.Body.Bytes(), &plan); e != nil {
				t.Fatal(e)
			}
		}
		return plan, err
	}
	const input = `{"assetId":"` + suggestionID + `","action":"directory"`
	preview, err := call(suggestionID, input+"}")
	if err != nil || preview.Applied || len(preview.Proof) != 64 || store.requester != "owner" || store.seed != suggestionID {
		t.Fatal(preview, err)
	}
	applied, err := call(suggestionID, input+`,"confirm":"`+preview.Proof+`"}`)
	if err != nil || !applied.Applied || preview.To != applied.To {
		t.Fatal(applied, err)
	}
	store.seed = ""
	for _, bad := range []string{input + `,"confirm":"bad"}`, input + `,"confirm":true}`, strings.Replace(input, "directory", "other", 1) + "}", strings.Replace(input, suggestionID, "bad", 1) + "}"} {
		if _, err := call(suggestionID, bad); err == nil || store.seed != "" {
			t.Fatal(bad, err)
		}
	}
	if _, err := call("bad", input+"}"); err == nil || store.seed != "" {
		t.Fatal("bad preset accepted")
	}
}
