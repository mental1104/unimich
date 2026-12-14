package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type exclusionRecorder struct {
	ports.AlbumCategoryStore
	user, key string
	enabled   bool
	calls     int
}

func (s *exclusionRecorder) SetTimelineExclusion(_ context.Context, user, key string, enabled bool) (bool, error) {
	s.user, s.key, s.enabled = user, key, enabled
	s.calls++
	return true, nil
}

func TestTimelineExclusionWrite(t *testing.T) {
	const id = "ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"
	actor := domain.Actor{User: domain.User{ID: "d48d65cd-72e5-48c6-b113-cbe3baf5a4cb"}}
	for _, key := range []string{id, "smart:" + id} {
		for _, enabled := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/%t", key, enabled), func(t *testing.T) {
				store := &exclusionRecorder{}
				s := Server{categories: application.NewAlbumCategories(store)}
				body := fmt.Sprintf(`{"method":"PUT","key":%q,"enabled":%t}`, key, enabled)
				r := httptest.NewRequest(http.MethodPut, "/api/fork/album-categories/timeline-exclusion", strings.NewReader(body))
				w := httptest.NewRecorder()
				if err := s.categoryExclusion(w, r, actor); err != nil {
					t.Fatal(err)
				}
				if w.Code != http.StatusNoContent || store.calls != 1 || store.user != actor.User.ID || store.key != key || store.enabled != enabled {
					t.Fatalf("status %d, write %+v", w.Code, store)
				}
			})
		}
	}
}

type headingRecorder struct {
	ports.AlbumCategoryStore
	user, group, heading string
	keys                 []string
}

func (s *headingRecorder) SetAlbumHeading(_ context.Context, user, group string, keys []string, heading string) (bool, error) {
	s.user, s.group, s.keys, s.heading = user, group, keys, heading
	return group != "stale", nil
}

func TestAlbumHeadingWrite(t *testing.T) {
	const id = "ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"
	actor := domain.Actor{User: domain.User{ID: "owner"}}
	store := &headingRecorder{}
	s := Server{categories: application.NewAlbumCategories(store)}
	call := func(payload string) error {
		r := httptest.NewRequest(http.MethodPut, "/api/fork/album-categories/heading", strings.NewReader(payload))
		w := httptest.NewRecorder()
		err := s.categoryHeading(w, r, actor)
		if err == nil && w.Code != http.StatusNoContent {
			t.Fatal(w.Code)
		}
		return err
	}
	base := fmt.Sprintf(`{"groupName":" Trips ","keys":[%q,"smart:%s"]`, strings.ToUpper(id), id)
	for _, heading := range []string{"City", "", strings.Repeat("旅", 60)} {
		store.user = ""
		if err := call(base + fmt.Sprintf(`,"heading":" %s "}`, heading)); err != nil || store.user != "owner" || store.group != "Trips" || store.heading != heading || len(store.keys) != 2 || store.keys[0] != id || store.keys[1] != "smart:"+id {
			t.Fatalf("%+v %v", store, err)
		}
	}
	store.user = ""
	valid := base + `,"heading":"Title"}`
	for _, bad := range []string{
		base + "}", base + `,"heading":null}`, base + `,"heading":123}`, base + `,"heading":"a\nline"}`, base + `,"heading":"\u0000"}`,
		base + `,"heading":"` + strings.Repeat("旅", 61) + `"}`, strings.Replace(valid, "Trips", " ", 1),
		strings.Replace(valid, "smart:", "", 1), strings.Replace(valid, "smart:", "wrong:", 1),
		`{"groupName":"Trips","keys":[],"heading":"City"}`,
		`{"groupName":"Trips","keys":["` + strings.Repeat(id+`","`, 1000) + id + `"],"heading":"City"}`,
	} {
		if err := call(bad); err == nil || store.user != "" {
			t.Fatalf("accepted invalid request (%d bytes)", len(bad))
		}
	}
	actor.SharedLink = &domain.SharedLink{}
	if err := call(valid); err == nil || store.user != "" {
		t.Fatal("accepted shared link")
	}
	actor.SharedLink = nil
	if f, ok := call(strings.Replace(valid, "Trips", "stale", 1)).(*domain.Fault); !ok || f.Kind != domain.Missing {
		t.Fatal("unavailable album should return 404")
	}
}

func (s *headingRecorder) SetAlbumHeadingOrder(_ context.Context, user, group string, titles []string) (bool, error) {
	s.user, s.group, s.keys = user, group, titles
	return group != "stale", nil
}

func TestAlbumHeadingOrder(t *testing.T) {
	actor := domain.Actor{User: domain.User{ID: "owner"}}
	store := &headingRecorder{}
	s := Server{categories: application.NewAlbumCategories(store)}
	call := func(payload string) error {
		r := httptest.NewRequest(http.MethodPut, "/api/fork/album-categories/heading-order", strings.NewReader(payload))
		w := httptest.NewRecorder()
		err := s.categoryHeadingOrder(w, r, actor)
		if err == nil && w.Code != http.StatusNoContent {
			t.Fatal(w.Code)
		}
		return err
	}
	valid := `{"groupName":" Trips ","headings":[" Hill "," Lake "]}`
	if err := call(valid); err != nil || store.user != "owner" || store.group != "Trips" || len(store.keys) != 2 || store.keys[0] != "Hill" || store.keys[1] != "Lake" {
		t.Fatalf("%+v %v", store, err)
	}
	store.user = ""
	for _, bad := range []string{
		`{}`, `{"groupName":"Trips"}`, `{"groupName":"Trips","headings":["Hill"]}`,
		strings.Replace(valid, " Trips ", " ", 1), strings.Replace(valid, " Trips ", "x\u0000", 1),
		strings.Replace(valid, " Lake ", "Hill", 1), strings.Replace(valid, " Lake ", " ", 1),
		strings.Replace(valid, " Lake ", `a\nb`, 1), strings.Replace(valid, `" Lake "`, "null", 1),
		strings.Replace(valid, " Lake ", strings.Repeat("😎", 31), 1),
		`{"groupName":"Trips","headings":["` + strings.Repeat(`Hill","`, 1000) + `Lake"]}`,
	} {
		if err := call(bad); err == nil || store.user != "" {
			t.Fatalf("accepted invalid payload of length %d", len(bad))
		}
	}
	actor.SharedLink = &domain.SharedLink{}
	if err := call(valid); err == nil || store.user != "" {
		t.Fatal("accepted shared link")
	}
	actor.SharedLink = nil
	if f, ok := call(strings.Replace(valid, "Trips", "stale", 1)).(*domain.Fault); !ok || f.Kind != domain.Missing {
		t.Fatal("invalid order should return 404")
	}
}
