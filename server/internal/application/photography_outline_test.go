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

func TestThirdRelationsAndSpace(t *testing.T) {
	rect := func(x, y, w, h float64) []outlinePoint {
		return []outlinePoint{{X: x, Y: y}, {X: x + w, Y: y}, {X: x + w, Y: y + h}, {X: x, Y: y + h}}
	}
	p := rect(.2, .2, .2, .5)
	e := outlineFixture(p)
	v := map[string]any{"year": "2026", "favorite": "yes"}
	proof := &ports.PhotoEvidence{}
	outlineMetrics(v, e, "thirdTop", proof)
	if v["thirdLeft"] != "both" || v["thirdRight"] != "far" || v["thirdTop"] != "topLeft" || v["thirdBottom"] != "bottomLeft" || proof.Guide.From.Y != 1./3 {
		t.Fatal(v, proof.Guide)
	}
	r := &ports.CameraReport{Years: map[string]*ports.GearYear{}}
	addReport(r, v)
	rows := r.Years["2026"].Rows
	if rows["thirdLeftSpace"]["both:marginRight"].Favorites != 1 || rows["thirdTopSpace"]["topLeft:marginBottom"].Total != 1 {
		t.Fatal(rows)
	}
	outlineMetrics(v, outlineFixture(rect(.1, .1, .1, .1), rect(.5, .1, .1, .1)), "thirdLeft", proof)
	if v["thirdLeft"] != "far" || proof.Guide.From.X != .2 {
		t.Fatal("gap between subjects", v)
	}
	outlineMetrics(v, outlineFixture(rect(.28, 1./3+.05, .15, .1)), "thirdTop", proof)
	if v["thirdLeft"] != "line" || v["thirdTop"] != "near" || math.Abs(proof.Guide.From.Y-proof.Guide.To.Y-.05) > 1e-9 {
		t.Fatal(v, proof.Guide)
	}
	f := researchTestFixture()
	f.extras[researchID(1)] = e
	q := ports.ResearchQuery{X: "thirdBottom", Sort: "asc", Limit: 10, Evidence: true, Selection: []ports.ResearchFilter{{Field: "thirdBottom", Bucket: "bottomLeft"}}}
	out, err := NewFraming(f, f).Research(t.Context(), researchActor("owner"), q)
	if err != nil || out.Matched != 1 || out.Valid != 1 || out.Photos[0].Evidence.Guide.To.Y != 2./3 {
		t.Fatal(out, err)
	}
}

func TestPortraitGridUsesSameShotAndFocalAsDrill(t *testing.T) {
	r := &ports.CameraReport{Years: map[string]*ports.GearYear{}}
	var cells outlineCells
	cells[0] = true
	v := map[string]any{"year": "2026", "camera": "test", "shot": "full", "topic": "snow+portrait", "focal": 50.0, "favorite": "yes", "rating": 4.0, "thirdLeft": "both", "coverage": cells, "marginLeft": 10.0, "marginRight": 25.0}
	addReport(r, v)
	v["shot"] = "waist"
	delete(v, "focal")
	addReport(r, v)
	v["topic"] = "snow"
	addReport(r, v)
	rows := r.Years["2026"].Rows
	if rows["thirdLeft"]["both"].Total != 3 || rows["portrait/all/all/thirdLeft"]["both"].Total != 2 || rows["portrait/waist/all/camera"]["test"].Total != 1 || rows["portrait/waist/4/thirdLeft"]["both"].Total != 0 {
		t.Fatal("scope leakage")
	}
	for _, key := range []string{"portrait/full/4/", "portrait/all/4/", "portrait/full/all/"} {
		if rows[key+"thirdLeft"]["both"].Favorites != 1 || rows[key+"coverage"]["0:0"].High != 1 || rows[key+"thirdLeftSpace"]["both:marginRight"].Total != 1 {
			t.Fatalf("missing %s", key)
		}
	}
}
