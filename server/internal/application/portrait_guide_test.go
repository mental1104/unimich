package application

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/ports"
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
	b.X = .39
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
