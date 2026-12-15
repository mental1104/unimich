package application

import (
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"testing"
)

func outlineFixture(paths ...[]outlinePoint) ports.ResearchEnrichment {
	r := ports.PhotoReview{Role: "single"}
	if len(paths) > 1 {
		r.Role = "group"
	}
	for i, p := range paths {
		r.Objects = append(r.Objects, ports.ReviewObject{Outline: p})
		r.Picks = append(r.Picks, i)
	}
	return ports.ResearchEnrichment{Frame: ports.FramingEntry{Version: "v1"}, Review: &ports.ReviewEntry{Review: r}}
}

func TestOutlineCoverage(t *testing.T) {
	// 凹形主体与第二个主体重叠。外接框内的空缺、刚好贴边的格子都不算覆盖。
	p := []outlinePoint{{X: .1, Y: .1}, {X: .4, Y: .1}, {X: .4, Y: .2}, {X: .2, Y: .2}, {X: .2, Y: .4}, {X: .1, Y: .4}}
	e := outlineFixture(p, p)
	v := map[string]any{"favorite": "yes", "year": "2026"}
	proof := &ports.PhotoEvidence{}
	outlineMetrics(v, e, "", proof)
	c := v["coverage"].(outlineCells)
	if !c[11] || !c[31] || !c[13] || c[33] || c[10] || c[14] || len(proof.Outlines) != 2 {
		t.Fatal(c)
	}
	if v["outlineLine"] != 0. || v["outlineCross"].(float64) <= 0 || v["marginLeft"] != 10. || v["marginBottom"] != 60. {
		t.Fatal(v)
	}
	r := &ports.CameraReport{Years: map[string]*ports.GearYear{}}
	addReport(r, v)
	rows := r.Years["2026"].Rows["coverage"]
	if len(rows) != 6 || rows["__valid"].Total != 1 || rows["1:1"].Favorites != 1 {
		t.Fatal(rows)
	}
	e.Review.Choice = &ports.ReviewChoice{Role: "single", Points: []outlinePoint{{X: .1, Y: .1}}}
	if selectedOutlines(e) != nil || selectedOutlines(outlineFixture(p, nil)) != nil || selectedOutlines(outlineFixture([]outlinePoint{{}, {}, {}})) != nil {
		t.Fatal("missing or overridden outlines accepted")
	}
}
func TestOutlineSelectionAndGuide(t *testing.T) {
	f := researchTestFixture()
	f.extras[researchID(1)] = outlineFixture([]outlinePoint{{X: .25, Y: .25}, {X: .65, Y: .25}, {X: .65, Y: .5}, {X: .25, Y: .5}})
	s := NewFraming(f, f)
	q := ports.ResearchQuery{X: "outlineCross", Sort: "asc", Limit: 10, Evidence: true, Selection: []ports.ResearchFilter{{Field: "coverage", Bucket: "6:4"}}}
	out, err := s.Research(t.Context(), researchActor("owner"), q)
	if err != nil || out.Matched != 1 || out.Valid != 1 || out.Photos[0].X != 0. || len(out.Photos[0].Evidence.Outlines) != 1 {
		t.Fatal(out, err)
	}
	g := out.Photos[0].Evidence.Guide
	if g == nil || g.From != g.To || math.Abs(g.To.X-1./3) > 1e-9 {
		t.Fatal(g)
	}
	q.Selection[0].Bucket = "6:5"
	out, err = s.Research(t.Context(), researchActor("owner"), q)
	if err != nil || out.Matched != 0 {
		t.Fatal(out, err)
	}
	q.Selection[0].Bucket = "10:1"
	if _, err = s.Research(t.Context(), researchActor("owner"), q); err == nil {
		t.Fatal("invalid cell accepted")
	}
}
