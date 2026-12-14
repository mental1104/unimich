package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

func (f *framingFixture) ReviewCandidates(_ context.Context, owner string, q ports.ReviewQuery, take int) ([]ports.ReviewEntry, error) {
	f.reviewQuery = q
	if owner != "owner" || take != q.Limit*3+1 {
		return nil, ports.ErrNotFound
	}
	rows := []ports.ReviewEntry{
		{ID: framingA, Version: "v1"}, {ID: framingB, Version: "v1"},
		{ID: framingC, Version: "v1", Scene: "x"}, {ID: framingA, Version: "v2", Scene: "x"},
	}
	if q.Filter == "dark" {
		rows = append([]ports.ReviewEntry{{}, {}}, rows...)
	}
	if q.Offset >= len(rows) {
		return nil, nil
	}
	return rows[q.Offset:min(len(rows), q.Offset+take)], nil
}

func (f *framingFixture) ReadReview(_ context.Context, owner, id, version string) (ports.ReviewEntry, error) {
	if owner != "owner" || id != framingA || version != "v2" {
		return ports.ReviewEntry{}, ports.ErrNotFound
	}
	return ports.ReviewEntry{ID: id, Version: version, Scene: "x", Review: ports.PhotoReview{Role: "overall"}}, nil
}

func (f *framingFixture) SaveChoice(_ context.Context, owner, id, version string, choice *ports.ReviewChoice) error {
	if owner != "owner" || id != framingA || version != "v2" {
		return ports.ErrNotFound
	}
	f.choices = append(f.choices, choice)
	return nil
}

func TestFramingReviewHTTP(t *testing.T) {
	const path = "/api/fork/framing/subjects"
	const single = "/" + framingA
	const clear = `{"version":"v2","choice":null}`
	f, s, call := framingTestServer(t, path)
	for _, p := range []string{"", single} {
		call("GET", p, "", 401)
	}
	call("PUT", single, clear, 401)
	f.permissions = []string{"asset.read"}
	call("PUT", single, clear, 403)
	f.permissions = []string{"asset.update"}
	call("GET", "", "", 403)
	call("GET", single, "", 403)
	call("PUT", single, clear, 403)
	f.permissions = []string{"asset.read", "asset.update"}
	for _, query := range []string{"?filter=", "?filter=manual", "?filter=single&filter=all", "?topic=snow", "?offset=-1", "?offset=1000001", "?limit=101", "?limit=0", "?limit=1.1"} {
		call("GET", query, "", 400)
	}
	var page ports.ReviewPage
	if raw := call("GET", "", "", 200); json.Unmarshal([]byte(raw), &page) != nil || f.reviewQuery.Filter != "all" || f.reviewQuery.Limit != 36 || f.batches != 1 || len(page.Items) != 2 || page.Items[0].ID != framingC || page.Items[1].ID != framingA || page.NextOffset != nil {
		t.Fatal(raw)
	}
	for _, filter := range []string{"single", "group", "overall", "uncertain", "bright", "dark", "balanced", "layered", "scenes"} {
		call("GET", "?filter="+filter, "", 200)
		if f.reviewQuery.Filter != filter {
			t.Fatal(filter)
		}
	}
	for _, tc := range []struct {
		query, id string
		next      int
	}{
		{"scenes&limit=1", framingC, 3},
		{"scenes&limit=1&offset=3", framingA, 0},
		{"dark&limit=1", "", 4},
		{"dark&limit=1&offset=4", framingC, 5},
		{"dark&limit=1&offset=5", framingA, 0},
	} {
		raw := call("GET", "?filter="+tc.query, "", 200)
		if json.Unmarshal([]byte(raw), &page) != nil || page.Items == nil || tc.id == "" && len(page.Items) != 0 ||
			tc.id != "" && (len(page.Items) != 1 || page.Items[0].ID != tc.id || page.Items[0].Scene != "x") ||
			tc.next == 0 && page.NextOffset != nil || tc.next != 0 && (page.NextOffset == nil || *page.NextOffset != tc.next) {
			t.Fatalf("%s page %s", tc.query, raw)
		}
	}
	call("GET", "/invalid", "", 400)
	call("GET", "/"+framingB, "", 404)
	call("GET", "/"+framingC, "", 404)
	call("PUT", "/"+framingB, clear, 404)
	call("PUT", "/"+framingC, `{"version":"v1","choice":null}`, 404)
	call("PUT", single, `{"version":"v1","choice":null}`, 409)
	for _, body := range []string{`{}`, `{"choice":null}`, `{"version":"v2"}`, `{"version":null,"choice":null}`, `{"version":"v2","choice":null,"other":2}`} {
		call("PUT", single, body, 400)
	}
	for _, choice := range []string{
		`{}`, `{"role":"none","points":[]}`, `{"role":"overall"}`, `{"role":"overall","points":null}`,
		`{"role":"uncertain","points":[{"x":0,"y":1}]}`, `{"role":"single","points":[]}`, `{"role":"single","points":[null]}`,
		`{"role":"single","points":[{"x":null,"y":1}]}`, `{"role":"single","points":[{"x":0}]}`,
		`{"role":"single","points":[{"x":-1,"y":0}]}`, `{"role":"single","points":[{"x":1,"y":2}]}`,
		`{"role":"group","points":[{"x":0,"y":0}]}`, `{"role":"single","points":[{"x":1,"y":0,"i":1}]}`,
		`{"role":"group","points":[` + strings.Repeat(`{"x":1,"y":1},`, 8) + `{"x":1,"y":1}]}`,
	} {
		call("PUT", single, `{"version":"v2","choice":`+choice+`}`, 400)
	}
	if len(f.choices) != 0 {
		t.Fatal("invalid write")
	}
	call("GET", single, "", 200)
	for _, choice := range []string{
		`{"role":"single","points":[{"x":1,"y":0}]}`,
		`{"role":"group","points":[{"x":0,"y":1},{"x":0.5,"y":0.2}]}`,
		`{"role":"overall","points":[]}`, `{"role":"uncertain","points":[]}`, `null`,
	} {
		raw := call("PUT", single, `{"version":"v2","choice":`+choice+`}`, 200)
		if !strings.Contains(raw, `"choice":`+choice) || !strings.Contains(raw, `"scene":"x"`) || !strings.Contains(raw, `"review":{"role":"overall"`) {
			t.Fatal(raw)
		}
	}
	if len(f.choices) != 5 || f.choices[0].Points[0].X != 1 || f.choices[1].Points[1].Y != 0.2 || f.choices[4] != nil {
		t.Fatal("invalid stored choices")
	}
	if sharedRouteEnabled("GET", path) || sharedRouteEnabled("GET", path+"/{id}") || sharedRouteEnabled("PUT", path+"/{id}") {
		t.Fatal("shared routes enabled")
	}
	for _, actor := range []domain.Actor{{}, {User: domain.User{ID: "owner"}, SharedLink: &domain.SharedLink{}}} {
		if _, err := s.framing.Reviews(t.Context(), actor, ports.ReviewQuery{Filter: "all", Limit: 36}); err == nil {
			t.Fatal("non-owner list")
		}
		if _, err := s.framing.Review(t.Context(), actor, framingA, nil); err == nil {
			t.Fatal("non-owner read")
		}
	}
}
