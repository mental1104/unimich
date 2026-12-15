package application

import (
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
)

func TestRaisedArmDoesNotMoveCenteredPortrait(t *testing.T) {
	// 主体居中偏下，右臂伸到右下交点。只保留合成轮廓。
	p := []outlinePoint{{X: .38, Y: .68}, {X: .43, Y: .59}, {X: .54, Y: .59}, {X: .70, Y: .65}, {X: .70, Y: .68}, {X: .58, Y: .71}, {X: .58, Y: 1}, {X: .38, Y: 1}}
	e := outlineFixture(p)
	e.Frame.Analysis = &ports.FramingAnalysis{Points: []ports.FramingSubject{
		{Kind: "shoulders", Confidence: .9, FramingPoint: outlinePoint{X: .51, Y: .72}},
		{Kind: "hips", Confidence: .9, FramingPoint: outlinePoint{X: .48, Y: .90}},
		{Kind: "face", Confidence: .9, FramingPoint: outlinePoint{X: .50, Y: .63}},
	}}
	for _, pose := range []*ports.FramingAnalysis{e.Frame.Analysis, nil} {
		e.Frame.Analysis = pose
		v := map[string]any{"topic": "portrait", "year": "2026", "shot": "waist", "focal": 50.0}
		proof := &ports.PhotoEvidence{}
		outlineMetrics(v, e, "placement", proof)
		if v["thirdRight"] != "bottomRight" || v["placement"] != "bottomCenter" || (proof.Guide != nil) != (pose != nil) {
			t.Fatal(v, proof.Guide)
		}
		if researchMatches(v, []ports.ResearchFilter{{Field: "placement", Bucket: "bottomRight"}}, false) || !researchMatches(v, []ports.ResearchFilter{{Field: "placement", Bucket: "bottomCenter"}}, false) {
			t.Fatal("wrong drill")
		}
		r := &ports.CameraReport{Years: map[string]*ports.GearYear{}}
		addReport(r, v)
		rows := r.Years["2026"].Rows
		if rows["portrait/waist/4/placement"]["bottomCenter"].Total != 1 || rows["placement"]["bottomRight"].Total != 0 {
			t.Fatal(rows)
		}
	}
}
func TestSubjectPlacement(t *testing.T) {
	rect := func(x, y float64) []outlinePoint {
		return []outlinePoint{{X: x - .06, Y: y - .1}, {X: x + .06, Y: y - .1}, {X: x + .06, Y: y + .1}, {X: x - .06, Y: y + .1}}
	}
	for i, want := range []string{"topLeft", "topCenter", "topRight", "middleLeft", "center", "middleRight", "bottomLeft", "bottomCenter", "bottomRight"} {
		p := rect(float64(i%3+2)/6, float64(i/3+2)/6)
		if got, _ := subjectPlacement([][]outlinePoint{p}, nil); got != want {
			t.Fatal(i, got)
		}
	}
	for _, paths := range [][][]outlinePoint{{rect(5.0/12, .7)}, {rect(.2, .5), rect(.8, .5)}} {
		if got, _ := subjectPlacement(paths, nil); got != "transition" {
			t.Fatal(got)
		}
	}
	// 身体向右侧倾，肩髋仍居中，轮廓右侧面积略多，轮廓外人脸不参与。
	p := []outlinePoint{{X: .44, Y: .25}, {X: .55, Y: .25}, {X: .55, Y: .38}, {X: .96, Y: .38}, {X: .96, Y: .62}, {X: .55, Y: .62}, {X: .55, Y: .75}, {X: .44, Y: .75}}
	a := &ports.FramingAnalysis{Points: []ports.FramingSubject{{Kind: "shoulders", Confidence: .8, FramingPoint: outlinePoint{X: .52, Y: .35}}, {Kind: "hips", Confidence: .9, FramingPoint: outlinePoint{X: .49, Y: .68}}, {Kind: "face", Confidence: 1, FramingPoint: outlinePoint{X: .9, Y: .1}}}}
	if got, _ := subjectPlacement([][]outlinePoint{p}, nil); got != "middleRight" {
		t.Fatal(got)
	}
	if got, axis := subjectPlacement([][]outlinePoint{p}, a); got != "center" || axis == nil {
		t.Fatal(got)
	}
}
