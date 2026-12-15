package application

import (
	"context"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
)

type researchFixture struct {
	gear *ports.Gear
	ports.FramingAssets
	ports.FramingIndex
	rows       []ports.ResearchPhoto
	extras     map[string]ports.ResearchEnrichment
	reads      int
	preference *ports.BlindPreference
}

func (f *researchFixture) ScanResearch(ctx context.Context, owner string, _ ports.ResearchScope, _ []string, _, _ string, visit func([]ports.ResearchPhoto) error) error {
	if owner != "owner" {
		return visit(nil)
	}
	copy := make([]ports.ResearchPhoto, len(f.rows))
	for i, p := range f.rows {
		v := map[string]any{}
		for k, x := range p.Values {
			v[k] = x
		}
		p.Values = v
		copy[i] = p
	}
	return visit(copy)
}
func (f *researchFixture) OpenResearch(context.Context) (ports.ResearchReader, error) { return f, nil }
func (f *researchFixture) Close() error                                               { return nil }
func (f *researchFixture) Batch(_ context.Context, owner string, keys []ports.FramingKey) (map[string]ports.ResearchEnrichment, error) {
	f.reads++
	out := map[string]ports.ResearchEnrichment{}
	if owner == "owner" {
		for _, k := range keys {
			e := f.extras[k.ID]
			if e.Frame.Version == k.Version {
				out[k.ID] = e
			}
		}
	}
	return out, nil
}
func (f *researchFixture) SavePreference(_ context.Context, _ string, p ports.BlindPreference) error {
	f.preference = &p
	return nil
}
func (f *researchFixture) ResearchScene(context.Context, string, string, string) ([]ports.ReviewEntry, error) {
	return nil, nil
}
func (f *researchFixture) FramingVersions(_ context.Context, owner string, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if owner == "owner" {
		for _, p := range f.rows {
			out[p.ID] = p.Version
		}
	}
	return out, nil
}
func researchID(n int) string                 { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
func researchActor(owner string) domain.Actor { return domain.Actor{User: domain.User{ID: owner}} }
func researchTestFixture() *researchFixture {
	f := &researchFixture{extras: map[string]ports.ResearchEnrichment{}}
	for i, n := range []any{24.0, 35.0, 49.0, nil, 0.0} {
		f.rows = append(f.rows, ports.ResearchPhoto{ID: researchID(i + 1), Version: "v1", Aperture: "4", Shutter: "1/125", Values: map[string]any{"day": "2026-01-01", "camera": "Body", "focal": n, "rating": float64(i%2 + 3), "ev": 0.0}})
	}
	return f
}
func TestPhotographyCountsDrilldownMissingAndIsolation(t *testing.T) {
	f := researchTestFixture()
	s := NewFraming(f, f)
	q := ports.ResearchQuery{X: "focal", Sort: "asc", Seed: "stable", Limit: 2}
	r, err := s.Research(t.Context(), researchActor("owner"), q)
	if err != nil {
		t.Fatal(err)
	}
	if r.Total != 5 || r.Valid != 3 || r.MissingX != 2 || r.Matched != 5 || r.NextOffset == nil || *r.NextOffset != 2 || f.reads != 0 {
		t.Fatalf("unexpected summary %+v reads=%d", r, f.reads)
	}
	sum := 0
	for _, c := range r.Cells {
		sum += c.Count
		q.Selection = []ports.ResearchFilter{{Field: "focal", Bucket: c.X}}
		q.Limit = 100
		drill, e := s.Research(t.Context(), researchActor("owner"), q)
		if e != nil || drill.Matched != c.Count || len(drill.Photos) != c.Count {
			t.Fatalf("inconsistent drilldown %+v: %+v %v", c, drill, e)
		}
	}
	if sum != r.Total {
		t.Fatal("distribution lost samples")
	}
	q.Selection = nil
	q.Filters = []ports.ResearchFilter{{Field: "rating", Bucket: "4"}}
	q.Y = "ev"
	r, err = s.Research(t.Context(), researchActor("owner"), q)
	if err != nil || r.Total != 2 || r.Valid != 1 || r.MissingY != 0 {
		t.Fatalf("cross %+v %v", r, err)
	}
	r, err = s.Research(t.Context(), researchActor("other"), q)
	if err != nil || r.Total != 0 || len(r.Photos) != 0 {
		t.Fatal("cross-account leak", r, err)
	}
	for _, sort := range []string{"asc", "desc", "typical", "random"} {
		q.Sort = sort
		q.Filters = nil
		r, err = s.Research(t.Context(), researchActor("owner"), q)
		if err != nil {
			t.Fatal(err)
		}
		if sort != "random" && r.Photos[len(r.Photos)-1].X != nil {
			t.Fatal("missing entered ranking")
		}
	}
}
func TestPhotographyUnavailableAndInvalidQueries(t *testing.T) {
	f := researchTestFixture()
	s := NewFraming(f, f)
	q := ports.ResearchQuery{X: "equivalentFocal", Sort: "asc", Limit: 48}
	r, e := s.Research(t.Context(), researchActor("owner"), q)
	if e != nil || r.Valid != 0 || r.MissingX != 5 {
		t.Fatal(r, e)
	}
	q.X = "subjectArea"
	r, e = s.Research(t.Context(), researchActor("owner"), q)
	if e != nil || r.Valid != 0 || f.reads != 1 {
		t.Fatal(r, e)
	}
	for _, bad := range []ports.ResearchQuery{{X: "sql", Limit: 48, Sort: "asc"}, {X: "focal", Limit: 101, Sort: "asc"}, {X: "focal", Limit: 48, Sort: "asc", From: "bad"}} {
		if _, e = s.Research(t.Context(), researchActor("owner"), bad); e == nil {
			t.Fatal("accepted invalid query")
		}
	}
	if _, e = s.Research(t.Context(), domain.Actor{}, q); e == nil {
		t.Fatal("anonymous access")
	}
}
func TestPhotographyPreferencesVersionedAndIndependent(t *testing.T) {
	f := researchTestFixture()
	s := NewFraming(f, f)
	p := ports.BlindPreference{A: ports.FramingKey{ID: researchID(1), Version: "v1"}, B: ports.FramingKey{ID: researchID(2), Version: "v1"}, Winner: researchID(1)}
	if e := s.Preference(t.Context(), researchActor("other"), p); e == nil || f.preference != nil {
		t.Fatal("foreign preference accepted")
	}
	if e := s.Preference(t.Context(), researchActor("owner"), p); e != nil || f.preference == nil {
		t.Fatal(e)
	}
	p.B.Version = "stale"
	if e := s.Preference(t.Context(), researchActor("owner"), p); e == nil {
		t.Fatal("stale preview accepted")
	}
	p.B.Version = "v1"
	p.Winner = ""
	if e := s.Preference(t.Context(), researchActor("owner"), p); e != nil || f.preference.Winner != "" {
		t.Fatal("undo failed", e)
	}
}
func TestPhotographyCorrectionsNeverInventMeasurements(t *testing.T) {
	delta := 20.0
	review := ports.ReviewEntry{Review: ports.PhotoReview{Role: "single", Picks: []int{0}, Objects: []ports.ReviewObject{{X: 0.1, Y: 0.9, Area: 12, Delta: &delta}}, Bands: []float64{10, 20, 30}}, Choice: &ports.ReviewChoice{Role: "single", Points: []ports.FramingPoint{{X: 0.8, Y: 0.2}}}}
	v := map[string]any{}
	researchEnrich(v, ports.ResearchEnrichment{Review: &review})
	if v["subjectX"] != 80.0 || v["subjectArea"] != nil || v["subjectDelta"] != 20.0 || v["bandMean"] != 20.0 {
		t.Fatal(v)
	}
	if researchBucket("ev", 0.0) == researchMissing || researchBucket("focal", nil) != researchMissing {
		t.Fatal("null and zero confused")
	}
}

func TestPhotographyOverlappingTopicsDrillExactBucket(t *testing.T) {
	f := researchTestFixture()
	for _, p := range f.rows {
		f.extras[p.ID] = ports.ResearchEnrichment{Frame: ports.FramingEntry{ID: p.ID, Version: p.Version, Snow: 0.7, Portrait: 0.7}}
	}
	e := f.extras[f.rows[0].ID]
	e.Frame.Snow = 0
	f.extras[f.rows[0].ID] = e
	s := NewFraming(f, f)
	q := ports.ResearchQuery{X: "topic", Sort: "asc", Limit: 48, Selection: []ports.ResearchFilter{{Field: "topic", Bucket: "portrait"}}}
	r, err := s.Research(t.Context(), researchActor("owner"), q)
	if err != nil || r.Matched != 1 {
		t.Fatal("single topic cell must not include overlapping cell", r, err)
	}
	q.Selection = nil
	q.Filters = []ports.ResearchFilter{{Field: "topic", Bucket: "portrait"}}
	r, err = s.Research(t.Context(), researchActor("owner"), q)
	if err != nil || r.Total != 5 {
		t.Fatal("topic scope must include overlapping members", r, err)
	}
}

func TestPhotographyRejectsSharedLink(t *testing.T) {
	f := researchTestFixture()
	s := NewFraming(f, f)
	a := researchActor("owner")
	a.SharedLink = &domain.SharedLink{}
	if _, err := s.Research(t.Context(), a, ports.ResearchQuery{X: "focal", Sort: "random", Limit: 48}); err == nil {
		t.Fatal("shared link entered research")
	}
}

func TestPhotographyExcludesInvalidCaptureEXIFFromAllResults(t *testing.T) {
	f := researchTestFixture()
	for i, ex := range [][2]string{{"", ""}, {"0", "1/125"}, {"NaN", "1/125"}, {"Infinity", "1/125"}, {"4", "0"}, {"4", "1/0"}, {"4", "unknown"}} {
		f.rows = append(f.rows, ports.ResearchPhoto{ID: researchID(100 + i), Version: "v1", Aperture: ex[0], Shutter: ex[1], Values: map[string]any{"focal": 35.0, "camera": "screenshot"}})
	}
	s := NewFraming(f, f)
	for _, x := range []string{"focal", "equivalentFocal", "subjectArea"} {
		r, err := s.Research(t.Context(), researchActor("owner"), ports.ResearchQuery{X: x, Sort: "random", Limit: 100})
		if err != nil || r.Total != 5 || r.Matched != 5 || len(r.Photos) != 5 {
			t.Fatalf("invalid EXIF in %s: %+v %v", x, r, err)
		}
		if _, ok := r.Facets["camera"]["screenshot"]; ok {
			t.Fatal("invalid EXIF polluted facets")
		}
	}
}

func (f *researchFixture) Gear(_ context.Context, user string) (ports.Gear, error) {
	if f.gear != nil {
		return *f.gear, nil
	}
	return ports.Gear{Cameras: []ports.Camera{{Model: "Body"}}}, nil
}
func (f *researchFixture) ReplaceGear(_ context.Context, user, rev string, g ports.Gear) (bool, error) {
	if f.gear != nil && f.gear.Revision != rev {
		return false, nil
	}
	f.gear = &g
	return true, nil
}

func TestCameraScopeControlsStatisticsAndDrilldown(t *testing.T) {
	f := researchTestFixture()
	f.gear = &ports.Gear{Cameras: []ports.Camera{}}
	actor := researchActor("owner")
	s := NewFraming(f, f)
	q := ports.ResearchQuery{X: "focal", Sort: "random", Limit: 48}
	assert := func(n int) {
		t.Helper()
		r, e := s.Research(t.Context(), actor, q)
		if e != nil || r.Total != n || len(r.Photos) != n || r.Matched != n || r.Facets["camera"]["Body"] != n {
			t.Fatal(r, e)
		}
	}
	assert(0)
	f.rows[0].Values["camera"] = "Old phone"
	f.rows[1].Values["day"] = "2020-01-01"
	f.rows[2].Values["lens"] = "Skip"
	f.rows[3].Values["day"] = "2026-01-02"
	_, e := s.Register(t.Context(), actor, ports.Gear{Cameras: []ports.Camera{{Model: "Body", From: "2026-01-01", To: "2026-01-01", Exclude: []string{"Skip"}}}})
	if e != nil {
		t.Fatal(e)
	}
	assert(1)
	q.Filters = []ports.ResearchFilter{{Field: "camera", Bucket: "Old phone"}}
	assert(0)
}

func TestPhotographyEvidenceMatchesCorrectedAnchor(t *testing.T) {
	f := researchTestFixture()
	f.rows = f.rows[:1]
	id := f.rows[0].ID
	f.extras[id] = ports.ResearchEnrichment{
		Frame:  ports.FramingEntry{Version: "v1", Manual: &ports.FramingPoint{X: 0.72, Y: 0.29}, Analysis: &ports.FramingAnalysis{Width: 600, Height: 400}},
		Review: &ports.ReviewEntry{Choice: &ports.ReviewChoice{Points: []ports.FramingPoint{{X: 0.24, Y: 0.62}}}}}
	svc := NewFraming(f, f)
	q := ports.ResearchQuery{X: "thirdsLine", Sort: "asc", Limit: 1, Evidence: true}
	out, err := svc.Research(t.Context(), researchActor("owner"), q)
	if err != nil || len(out.Photos) != 1 {
		t.Fatal(err)
	}
	p := out.Photos[0]
	if p.Evidence == nil || p.Evidence.Anchor.X != 0.72 || p.Evidence.Subject.X != 0.24 || !p.Evidence.Review || p.X.(float64) < 5.33 || p.X.(float64) > 5.34 {
		t.Fatal(p)
	}
	q.Evidence = false
	if r, e := svc.Research(t.Context(), researchActor("owner"), q); e != nil || r.Photos[0].Evidence != nil {
		t.Fatal(e)
	}
}
