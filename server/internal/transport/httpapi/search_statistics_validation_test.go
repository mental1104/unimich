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
