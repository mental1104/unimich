package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
)

type portraitFixture struct {
	*researchFixture
	digest, revision string
	saved            *ports.PortraitSnapshot
}

func (f *portraitFixture) OpenResearch(context.Context) (ports.ResearchReader, error) { return f, nil }
func (f *portraitFixture) ResearchRevision() string                                   { return f.revision }
func (f *portraitFixture) LoadPortraits() (*ports.PortraitSnapshot, error)            { return f.saved, nil }
func (f *portraitFixture) PublishPortraits(v *ports.PortraitSnapshot) error           { f.saved = v; return nil }
func (f *portraitFixture) PortraitSources(context.Context) (map[string]map[string]ports.PortraitFeature, error) {
	return map[string]map[string]ports.PortraitFeature{"owner": {researchID(1): {FramingKey: ports.FramingKey{ID: researchID(1), Version: "v1"}, Digest: f.digest}}}, nil
}
func TestPortraitIncremental(t *testing.T) {
	f := &portraitFixture{researchFixture: researchTestFixture(), digest: "a", revision: "one"}
	id := researchID(1)
	f.extras[id] = ports.ResearchEnrichment{Frame: ports.FramingEntry{ID: id, Version: "v1", Portrait: 1}}
	run := func(n int) {
		t.Helper()
		snapshot, count, err := buildPortraits(t.Context(), f, f.saved, f.revision)
		if err != nil || count != n || snapshot.Owners["owner"][id].Topic != "portrait" {
			t.Fatalf("count %d err %v", count, err)
		}
	}
	run(1)
	f.revision = "two"
	run(0)
	f.digest = "b"
	run(1)
	if f.reads != 2 {
		t.Fatal(f.reads)
	}
	if _, _, err := buildPortraits(t.Context(), f, f.saved, "stale"); err == nil || f.saved.Revision != "two" {
		t.Fatal("stale snapshot published")
	}
}
func TestPortraitSampleSkipsLibraryEvidence(t *testing.T) {
	f := researchTestFixture()
	s := NewFraming(f, f)
	s.portraits = func(owner string) (map[string]ports.PortraitFeature, error) {
		return map[string]ports.PortraitFeature{
			researchID(1): {FramingKey: ports.FramingKey{Version: "v1"}, Topic: "portrait", Placement: "bottomCenter", Shot: "waist"},
			researchID(2): {FramingKey: ports.FramingKey{Version: "old"}, Topic: "portrait", Placement: "bottomCenter", Shot: "waist"},
		}, nil
	}
	q := ports.ResearchQuery{X: "placement", Y: "shot", Sort: "random", Limit: 24, Filters: []ports.ResearchFilter{{Field: "topic", Bucket: "portrait"}}, Selection: []ports.ResearchFilter{{Field: "placement", Bucket: "bottomCenter"}}}
	for _, evidence := range []bool{false, true} {
		q.Evidence = evidence
		r, err := s.Research(t.Context(), researchActor("owner"), q)
		if err != nil || r.Total != 1 || r.Matched != 1 || r.Photos[0].Y != "waist" || r.Photos[0].ID != researchID(1) {
			t.Fatalf("%+v %v", r, err)
		}
	}
	if f.reads != 1 {
		t.Fatal(f.reads)
	}
}
