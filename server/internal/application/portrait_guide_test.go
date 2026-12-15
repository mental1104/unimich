package application

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/ports"
	"slices"
	"testing"
)

func TestPortraitGuideScaleAndHead(t *testing.T) {
	var a ports.FramingAnalysis
	if err := json.Unmarshal([]byte(`{"width":1500,"height":1000,"points":[{"kind":"person","box":{"x":0.2,"y":0.21,"width":0.48,"height":0.79}},{"kind":"shoulders","x":0.33,"y":0.44,"confidence":0.9},{"kind":"hips","x":0.35,"y":0.81,"confidence":0.9},{"kind":"eye","x":0.32,"y":0.34,"confidence":0.9},{"kind":"eye","x":0.36,"y":0.34,"confidence":0.9}]}`), &a); err != nil {
		t.Fatal(err)
	}
	e := ports.ResearchEnrichment{Frame: ports.FramingEntry{Portrait: 1, Analysis: &a}}
	run := func() (map[string]any, *ports.PortraitGuide) {
		v := map[string]any{}
		researchEnrich(v, e)
		g := portraitGuide(v, e)
		return v, g
	}
	v, g := run()
	if g == nil || !g.Aligned || v["portraitJoint"] != "axisLeftOn" || v["shot"] != "waist" {
		t.Fatal(v, g)
	}
	a.Points[2].X = .51
	_, g = run()
	if g.Aligned || g.Layout != "axisOther" {
		t.Fatal(g)
	}
	a.Points = a.Points[:1]
	if _, g = run(); g != nil {
		t.Fatal("invented missing axis")
	}
	b := a.Points[0].Box
	b.X = .64
	b.Y = .60
	b.Height = .13
	b.Width = .04
	v, g = run()
	if g == nil || v["shot"] != "staffage" || g.Layout != "pointBR" || !g.Point {
		t.Fatal(v, g)
	}
	b.X = .32
	b.Height = .15
	v, g = run()
	if v["shot"] != "staffage" || g.Layout != "pointBL" {
		t.Fatal(v, g)
	}
	b.X = .41
	b.Y = .67
	b.Height = .18
	v, g = run()
	if v["shot"] != "environment" || g.Lesson != "pointGap" {
		t.Fatal(v, g)
	}
	b.X = .48
	b.Y = .41
	_, g = run()
	if g.Layout != "pointCenter" || g.Lesson != "" {
		t.Fatal(g)
	}
	e.Frame.Manual = &ports.FramingPoint{X: .5, Y: .5}
	if _, g = run(); g != nil {
		t.Fatal("manual override ignored")
	}
}

func TestScenicOverlapAndReport(t *testing.T) {
	var a ports.FramingAnalysis
	if err := json.Unmarshal([]byte(`{"width":800,"height":600,"points":[{"kind":"person","confidence":0.9,"box":{"x":0.28,"y":0.58,"width":0.1,"height":0.3}},{"kind":"shoulders","x":0.33,"y":0.63,"confidence":0.9},{"kind":"hips","x":0.33,"y":0.75,"confidence":0.9},{"kind":"knees","x":0.33,"y":0.8,"confidence":0.9},{"kind":"ankles","x":0.33,"y":0.86,"confidence":0.9}]}`), &a); err != nil {
		t.Fatal(err)
	}
	e := ports.ResearchEnrichment{Frame: ports.FramingEntry{Portrait: 1, Analysis: &a}}
	v := map[string]any{"year": "2026", "camera": "Test", "focal": 35.0}
	researchEnrich(v, e)
	g := portraitGuide(v, e)
	if v["shot"] != "full" || g == nil || g.Layout != "axisLeft" || g.Scenic == nil || g.Scenic.Layout != "pointBL" {
		t.Fatal(v, g)
	}
	v["guide"] = g
	r := ports.CameraReport{Years: map[string]*ports.GearYear{}}
	addReport(&r, v)
	for _, y := range r.Years {
		for k, b := range map[string]string{"all/all/camera": "Test", "full/all/portraitLayout": "axisLeft", "environment/all/portraitLayout": "pointBL", "environment/all/portraitPattern": "pointNatural"} {
			if y.Rows["portrait/"+k][b].Total != 1 {
				t.Fatal(k, b)
			}
		}
	}
	for _, tag := range []string{"pointNatural", "pointLeft", "pointLow", "pointLower"} {
		filters := []ports.ResearchFilter{{Field: "shot", Bucket: "environment"}, {Field: "portraitPattern", Bucket: tag}}
		if !portraitMatches(ports.PortraitFeature{Shot: "full", Guide: g}, filters) {
			t.Fatal(tag)
		}
		selectGuide(v, requestedGuide(g, filters), filters)
		if !researchMatches(v, filters, true) {
			t.Fatal(v)
		}
	}
	a.Points[0].Box.Y = .69
	if scenicCandidate(e, true) != nil {
		t.Fatal("bottom crop")
	}
}
func TestScenicCandidates(t *testing.T) {
	var a ports.FramingAnalysis
	e := ports.ResearchEnrichment{Frame: ports.FramingEntry{Analysis: &a}, Review: &ports.ReviewEntry{}}
	e.Review.Review.Objects = []ports.ReviewObject{{ClassID: 0, Score: .7, Outline: []ports.FramingPoint{{X: .46, Y: .71}, {X: .54, Y: .71}, {X: .5, Y: .83}}}}
	v := map[string]any{"topic": "snow"}
	g := portraitGuide(v, e)
	if g == nil || g.Source != "outline" || v["topic"] != "snow+portrait" || v["shot"] != "staffage" || g.Layout != "pointOther" || !slices.Contains(g.Patterns, "pointMidLow") {
		t.Fatal(g, v)
	}
	e.Frame.PortraitLabel = "no"
	if portraitGuide(v, e) != nil {
		t.Fatal("manual exclusion ignored")
	}
	e.Frame.PortraitLabel = ""
	e.Review.Review.Objects[0].Score = .49
	if portraitGuide(v, e) != nil {
		t.Fatal("weak detection")
	}
	if err := json.Unmarshal([]byte(`{"points":[{"kind":"person","confidence":0.8,"box":{"x":0.56,"y":0.6,"width":0.07,"height":0.12}},{"kind":"person","confidence":0.9,"box":{"x":0.69,"y":0.62,"width":0.08,"height":0.11}}]}`), &a); err != nil {
		t.Fatal(err)
	}
	g = portraitGuide(v, e)
	if g == nil || g.Scale != "group" || g.Layout != "pointBR" || !slices.Contains(g.Patterns, "pointExact") {
		t.Fatal(g)
	}
	a.Points[0].Box.X = .1
	if portraitGuide(v, e) != nil {
		t.Fatal("distant people merged")
	}
}
