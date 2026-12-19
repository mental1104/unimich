package httpapi

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type eventStatisticsStore struct {
	ports.SearchStore
	query domain.StructuredSearch
	calls int
}

func (s *eventStatisticsStore) SearchStructuredCount(_ context.Context, _ string, q domain.StructuredSearch) (int64, error) {
	s.query = q
	s.calls++
	return 5, nil
}

func TestEventStatistics(t *testing.T) {
	store := &eventStatisticsStore{}
	server := &Server{search: application.NewSearch(store, nil)}
	actor := domain.Actor{User: domain.User{ID: "owner"}, Session: &domain.Session{}}
	call := func(circle string) (string, error) {
		body := `{"filter":{"takenAt":{"gte":"2026-10-07T00:55:43.000+08:00","lte":"2026-10-07T00:55:43.999+08:00"},"forkGeo":{"within":` + circle + `},"visibility":{"eq":"timeline"}}}`
		request := httptest.NewRequest("POST", "/api/search/statistics", strings.NewReader(body))
		result := httptest.NewRecorder()
		err := server.searchStatistics(result, request, actor)
		return strings.TrimSpace(result.Body.String()), err
	}
	body, err := call("[30,118,100]")
	if err != nil || body != `{"total":5}` {
		t.Fatal(body, err)
	}
	var geo, start, end bool
	for _, condition := range store.query.Filter.Conditions {
		switch condition.Field {
		case "forkGeo":
			geo = condition.Operator == "within" && slices.Equal(condition.Value.Numbers, []float64{30, 118, 100})
		case "takenAt":
			if condition.Operator == "gte" {
				start = condition.Value.Date.UTC().Format("2006-01-02T15:04:05.000Z") == "2026-10-06T16:55:43.000Z"
			}
			if condition.Operator == "lte" {
				end = condition.Value.Date.UTC().Format("2006-01-02T15:04:05.000Z") == "2026-10-06T16:55:43.999Z"
			}
		}
	}
	if !geo || !start || !end {
		t.Fatal(store.query.Filter)
	}
	for _, bad := range []string{"3", "[30,118]", "[30,118,1,0]", "[30,null,100]", `[30,"118",100]`, "[91,118,1]", "[30,181,1]", "[30,118,0]"} {
		if _, err := call(bad); err == nil {
			t.Errorf("accepted circle %s", bad)
		}
	}
	if store.calls != 1 {
		t.Fatalf("expected one valid count, got %d", store.calls)
	}
}

func TestAlbumGroupStatistics(t *testing.T) {
	store := &eventStatisticsStore{}
	server := &Server{search: application.NewSearch(store, nil)}
	actor := domain.Actor{User: domain.User{ID: "owner"}, Session: &domain.Session{}}
	call := func(filter string) error {
		request := httptest.NewRequest("POST", "/api/search/statistics", strings.NewReader(`{"filter":`+filter+`}`))
		return server.searchStatistics(httptest.NewRecorder(), request, actor)
	}
	const groups = `"forkGroups":{"any":[{"directory":{"path":"/games/example","recursive":false},"mediaType":"video"},{"directory":{"path":"/**/example","recursive":true},"make":"console","mediaType":"image"},{"fileName":{"operator":"endsWith","values":["_s.jpg","_s.mp4"]},"directory":{"path":"/**/example","recursive":true}}]}`
	for _, media := range []string{"VIDEO", "IMAGE", ""} {
		filter := `{"visibility":{"eq":"timeline"},"trashedAt":{"eq":null},` + groups
		if media != "" {
			filter += `,"type":{"eq":"` + media + `"}`
		}
		if err := call(filter + "}"); err != nil {
			t.Fatal(media, err)
		}
		var got string
		var branches int
		for _, c := range store.query.Filter.Conditions {
			switch c.Field {
			case "type":
				got = c.Value.Text
			case "forkGroups":
				branches = len(c.Value.Groups)
			}
		}
		if got != media || branches != 3 {
			t.Fatal(media, store.query.Filter)
		}
	}
	for _, bad := range []string{`{"forkGroups":{"any":[]}}`, `{"forkGroups":{"any":[{"anyOf":[{"city":"test"}]}]}}`, `{"or":[{` + groups + `}]}`, `{"unexpected":{}}`, `{"forkGroups":{"all":[{"city":"test"}]}}`} {
		if err := call(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if store.calls != 3 {
		t.Fatal(store.calls)
	}
}

func TestAlbumCountOptIn(t *testing.T) {
	store := &eventStatisticsStore{}
	server := &Server{search: application.NewSearch(store, nil)}
	actor := domain.Actor{User: domain.User{ID: "owner"}, Session: &domain.Session{}}
	for _, value := range []string{"", "1", "no"} {
		request := httptest.NewRequest("POST", "/api/search/statistics", strings.NewReader(`{"filter":{"visibility":{"eq":"timeline"}}}`))
		request.Header.Set("X-Unimich-Album-Count", value)
		if err := server.searchStatistics(httptest.NewRecorder(), request, actor); err != nil || store.query.CacheAlbumCount != (value == "1") {
			t.Fatalf("cache flag %q: %v", value, err)
		}
	}
}

func (s *eventStatisticsStore) SearchAlbumMedia(_ context.Context, _ string, _ bool, filters []domain.AlbumMediaFilter) ([]*domain.AlbumMedia, error) {
	s.calls++
	out := make([]*domain.AlbumMedia, len(filters))
	for i, f := range filters {
		if f.Structured != nil {
			s.query = *f.Structured
			out[i] = &domain.AlbumMedia{Image: true, Video: true}
		}
		if f.Legacy != nil {
			out[i] = &domain.AlbumMedia{Video: true}
		}
	}
	return out, nil
}

func TestAlbumMediaBatch(t *testing.T) {
	store := &eventStatisticsStore{}
	server := &Server{search: application.NewSearch(store, nil)}
	actor := domain.Actor{User: domain.User{ID: "owner"}, Session: &domain.Session{}}
	call := func(body string) (string, error) {
		w := httptest.NewRecorder()
		err := server.albumMedia(w, httptest.NewRequest("POST", "/api/fork/albums/media", strings.NewReader(body)), actor)
		return strings.TrimSpace(w.Body.String()), err
	}
	body, err := call(`[{"type":"VIDEO"},{"filter":{"forkGroups":{"any":[{"mediaType":"video"},{"mediaType":"image"}]},"visibility":{"eq":"timeline"}}},{"filter":{"unknown":{}}},{"visibility":"locked"},{"filter":{"visibility":{"eq":"locked"}}}]`)
	if err != nil || body != `[{"image":false,"video":true},{"image":true,"video":true},null,null,null]` || len(store.query.Filter.Conditions) != 2 {
		t.Fatal(body, err)
	}
	for _, bad := range []string{"[]", "null", "{}", "[" + strings.Repeat("{},", 128) + "{}]"} {
		if _, err := call(bad); err == nil {
			t.Fatal("accepted invalid batch")
		}
	}
	actor.SharedLink = &domain.SharedLink{}
	if _, err := call("[{}]"); err == nil || store.calls != 1 {
		t.Fatal("shared link allowed")
	}
}
