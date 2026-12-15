package application

import (
	"github.com/mental1104/immich/server/internal/ports"
	"strconv"
	"testing"
)

func TestPortraitStudyRangeAndZone(t *testing.T) {
	f := researchTestFixture()
	f.gear = &ports.Gear{Cameras: []ports.Camera{{Model: "Body", Format: "aps"}}}
	s := NewFraming(f, f)
	s.portraits = func(owner string) (map[string]ports.PortraitFeature, error) {
		result := map[string]ports.PortraitFeature{}
		for _, p := range f.rows {
			result[p.ID] = ports.PortraitFeature{FramingKey: ports.FramingKey{ID: p.ID, Version: p.Version}, Topic: "portrait", Shot: "full", Guide: &ports.PortraitGuide{Layout: "axisLeft", Target: ports.FramingPoint{X: .38, Y: .12}, Axis: &ports.OutlineGuide{From: ports.FramingPoint{Y: .25}, To: ports.FramingPoint{Y: .51}}}}
		}
		return result, nil
	}
	q := ports.ResearchQuery{PortraitSummary: true, X: "portraitLayout", Sort: "typical", Limit: 1, Filters: []ports.ResearchFilter{{Field: "topic", Bucket: "portrait"}, {Field: "focalRange", Bucket: "35:49"}}}
	run := func(n int) ports.ResearchResult {
		t.Helper()
		r, e := s.Research(t.Context(), researchActor("owner"), q)
		if e != nil || r.Matched != n {
			t.Fatalf("%v %+v", e, r)
		}
		return r
	}
	r := run(2)
	if r.Facets["portraitZone"]["cross0"] != 2 || r.Facets["portraitZone"]["grid4"] != 2 || r.Covers["axisLeft"].ID == "" || r.Facets["eqRange"]["36"] != 1 {
		t.Fatal(r)
	}
	q.Sort = "random"
	seen := map[string]bool{}
	for i := range 16 {
		q.Seed = strconv.Itoa(i)
		page := run(2)
		id := page.Photos[0].ID
		if page.Covers["axisLeft"].ID != id || page.Covers["grid4"].ID != id || run(2).Photos[0].ID != id {
			t.Fatal("unstable cover")
		}
		seen[id] = true
	}
	if len(seen) != 2 {
		t.Fatal("fixed cover")
	}
	q.Filters[1] = ports.ResearchFilter{Field: "eqRange", Bucket: "52.5:52.5"}
	q.Filters = append(q.Filters, ports.ResearchFilter{Field: "portraitZone", Bucket: "heat33"})
	run(1)
	q.Filters[2].Bucket = "heat13"
	run(0)
	q.Filters[1].Bucket = "49:35"
	if _, err := s.Research(t.Context(), researchActor("owner"), q); err == nil {
		t.Fatal("inverted range accepted")
	}
}
