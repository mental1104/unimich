package httpapi

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type browseRecorder struct {
	ports.IdentityStore
	key string
}

func (s *browseRecorder) MergeBrowseSnapshot(_ context.Context, user, scope string, p map[string]string, initial bool) error {
	s.key = user + scope + p["sort"]
	return nil
}
func (s *browseRecorder) BrowseSnapshot(_ context.Context, user, scope string) (map[string]string, error) {
	return map[string]string{"sort": "random"}, nil
}
func TestBrowseSnapshot(t *testing.T) {
	const id = "ac113731-2978-467e-b450-ba71986f1011"
	const scope = "album:smart:" + id
	store := &browseRecorder{}
	server := Server{identity: application.NewIdentity(store, nil, nil, nil)}
	actor := domain.Actor{User: domain.User{ID: id}}
	call := func(method, key, user, body string) (int, error) {
		r := httptest.NewRequest(method, "/?userId="+user, strings.NewReader(body))
		rc := chi.NewRouteContext()
		rc.URLParams.Add("scope", key)
		w := httptest.NewRecorder()
		err := server.browseSnapshot(w, r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc)), actor)
		return w.Code, err
	}
	if code, err := call("PATCH", scope, id, `{"sort":"random","media":"IMAGE","ratings":"5,0","albumFilter":"favorite"}`); err != nil || code != 204 || store.key != id+scope+"random" {
		t.Fatal(code, err, store.key)
	}
	if code, err := call("PATCH", "albums", id, `{"categoryOrder":"`+id+`"}`); err != nil || code != 204 {
		t.Fatal(code, err)
	}
	if _, err := call("GET", "albums", id, ""); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"categoryOrder":"x"}`, `{"categoryOrder":"` + id + `,` + id + `"}`, `{"sort":"latest"}`} {
		if _, err := call("PATCH", "albums", id, body); err == nil {
			t.Fatal(body)
		}
	}
	store.key = ""
	for _, tc := range [][3]string{{"person:" + id, id, `{"media":"VIDEO"}`}, {scope, id, `{"ratings":"5,5"}`}, {scope, id, `{"sort":"desc"}`}, {scope, id, `{"seed":"7"}`}, {scope, id, `{}`}, {"album:x", id, `{"sort":"random"}`}, {scope, "other", `{"sort":"latest"}`}} {
		if _, err := call("PATCH", tc[0], tc[1], tc[2]); err == nil {
			t.Fatal(tc)
		}
	}
	actor.Key = &domain.APIKey{Permissions: []string{"userPreference.read"}}
	if _, err := call("GET", scope, id, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := call("PATCH", scope, id, `{"sort":"latest"}`); err == nil || store.key != "" {
		t.Fatal("unexpected write")
	}
}
