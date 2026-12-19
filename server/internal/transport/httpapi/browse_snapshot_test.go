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
	s.key = user + scope + p["sort"] + p["cityMinimum"]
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
	// 普通相簿和智能相簿可混排，拒绝重复、错误前缀、跨账号和其他字段。
	mixed := `{"order":"` + id + `,smart:` + id + `"}`
	if code, err := call("PATCH", "album-order", id, mixed); err != nil || code != 204 {
		t.Fatal(code, err)
	}
	if _, err := call("GET", "album-order", id, ""); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "smart:", "smart:smart:" + id, id + "," + id, "smart:" + id + ",smart:" + id} {
		if _, err := call("PATCH", "album-order", id, `{"order":"`+bad+`"}`); err == nil {
			t.Fatal(bad)
		}
	}
	for _, invalid := range [][3]string{{"album-order", "other", mixed}, {"people", id, mixed}, {"album-order", id, `{"sort":"latest"}`}} {
		if _, err := call("PATCH", invalid[0], invalid[1], invalid[2]); err == nil {
			t.Fatal(invalid)
		}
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
	store.key = ""
	const hidden = "smart-hidden"
	batch := `{"` + id + `":"true","ac113731-2978-467e-b450-ba71986f1012":"false"}`
	if code, err := call("PATCH", hidden, id, batch); err != nil || code != 204 || store.key != id+hidden {
		t.Fatal(code, err, store.key)
	}
	if _, err := call("GET", hidden, id, ""); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][2]string{{"other", batch}, {id, `{"sort":"latest"}`}, {id, `{"` + id + `":"1"}`}} {
		if _, err := call("PATCH", hidden, invalid[0], invalid[1]); err == nil {
			t.Fatal(invalid)
		}
	}
	store.key = ""
	for _, value := range []string{"1", "10", "20", "50", "100"} {
		if code, err := call("PATCH", "map", id, `{"cityMinimum":"`+value+`"}`); err != nil || code != 204 || store.key != id+"map"+value {
			t.Fatal(code, err, store.key)
		}
	}
	if code, err := call("GET", "map", id, ""); err != nil || code != 200 {
		t.Fatal(code, err)
	}
	for _, body := range []string{`{"cityMinimum":"0"}`, `{"cityMinimum":"11"}`, `{"ratings":"all"}`, `{"cityMinimum":"50","sort":"latest"}`} {
		if _, err := call("PATCH", "map", id, body); err == nil {
			t.Fatal(body)
		}
	}
	if _, err := call("PATCH", "map", "other", `{"cityMinimum":"20"}`); err == nil {
		t.Fatal("cross-account update")
	}
	if _, err := call("GET", "map", "other", ""); err == nil {
		t.Fatal("cross-account read")
	}
	store.key = ""
	actor.Key = &domain.APIKey{Permissions: []string{"userPreference.read"}}
	if _, err := call("GET", scope, id, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := call("PATCH", scope, id, `{"sort":"latest"}`); err == nil || store.key != "" {
		t.Fatal("unexpected write")
	}
}
