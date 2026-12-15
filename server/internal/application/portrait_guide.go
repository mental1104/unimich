package application

import (
	"github.com/mental1104/immich/server/internal/ports"
	"math"
)

// 沙漠相簿单人样本中，15% 前后肩髋可用率出现明显变化，24.1% 为高度下四分位。
// 仅供选择参考方式，不把有意留白或居中构图视为错误。
const (
	staffageHeight = .15
	scenicHeight   = .241
	guideTolerance = .05
)

func portraitGuide(v map[string]any, e ports.ResearchEnrichment) *ports.PortraitGuide {
	a := e.Frame.Analysis
	if a == nil || (v["topic"] != "portrait" && v["topic"] != "snow+portrait") || v["shot"] == "multiple" || e.Frame.Manual != nil || e.Review != nil && e.Review.Choice != nil {
		return nil
	}
	var person *ports.FramingSubject
	for i := range a.Points {
		p := &a.Points[i]
		if p.Kind == "person" {
			if person != nil {
				return nil
			}
			person = p
		}
	}
	if person == nil || person.Box == nil {
		return nil
	}
	b := person.Box
	if b.X < 0 || b.Y < 0 || b.Width <= 0 || b.Height <= 0 || b.X+b.Width > 1.000001 || b.Y+b.Height > 1.000001 {
		return nil
	}
	pt := func(x, y float64) ports.FramingPoint { return ports.FramingPoint{X: x, Y: y} }
	g := &ports.PortraitGuide{Body: ports.OutlineGuide{From: pt(b.X, b.Y), To: pt(b.X+b.Width, b.Y+b.Height)}}
	candidates := map[string][]ports.FramingPoint{}
	for _, p := range a.Points {
		if p.Confidence >= .45 && p.X >= b.X && p.X <= b.X+b.Width && p.Y >= b.Y && p.Y <= b.Y+b.Height {
			candidates[p.Kind] = append(candidates[p.Kind], p.FramingPoint)
		}
	}
	single := func(k string) *ports.FramingPoint {
		list := candidates[k]
		if len(list) != 1 {
			return nil
		}
		return &list[0]
	}
	mid := func(l, r ports.FramingPoint) ports.FramingPoint { return pt((l.X+r.X)/2, (l.Y+r.Y)/2) }
	g.Target = mid(g.Body.From, g.Body.To)
	shoulders, hips := single("shoulders"), single("hips")
	if shoulders != nil && hips != nil && hips.Y-shoulders.Y > b.Height*.1 {
		g.Axis = &ports.OutlineGuide{From: *shoulders, To: *hips}
	}
	// 横卧或横向占据大范围的主体不能只由高度判成点景。
	if b.Height <= scenicHeight && b.Width <= scenicHeight {
		v["shot"] = "environment"
		if b.Height <= staffageHeight && b.Width <= staffageHeight {
			v["shot"] = "staffage"
		}
		g.Point = true
		ix, iy := 0, 0
		if g.Target.X > .5 {
			ix = 1
		}
		if g.Target.Y > .5 {
			iy = 1
		}
		g.Reference = pt(float64(ix+1)/3, float64(iy+1)/3)
		dx, dy := math.Abs(g.Target.X-g.Reference.X), math.Abs(g.Target.Y-g.Reference.Y)
		g.Layout = "pointOther"
		if math.Max(dx, dy) <= guideTolerance {
			g.Layout = [4]string{"pointTL", "pointTR", "pointBL", "pointBR"}[2*iy+ix]
		} else if math.Abs(g.Target.X-.5) <= guideTolerance && math.Abs(g.Target.Y-.5) <= guideTolerance {
			g.Layout = "pointCenter"
		} else if math.Max(dx, dy) <= .115 {
			g.Lesson = "pointGap"
		}
	} else {
		if v["shot"] == "environment" {
			v["shot"] = "figure"
			if g.Axis != nil && single("knees") != nil && single("ankles") != nil {
				v["shot"] = "full"
			}
		}
		if g.Axis == nil {
			return nil
		}
		g.Target = mid(g.Axis.From, g.Axis.To)
		// 以躯干两端共同约束站位，手臂或单个关键点触线不算沿线。
		x := g.Target.X
		g.Reference = pt(1.0/3, 1.0/3)
		g.Layout = "axisOther"
		name := "axisLeft"
		if x > .5 {
			g.Reference.X = 2.0 / 3
			name = "axisRight"
		}
		gap := func(line float64) float64 { return math.Max(math.Abs(shoulders.X-line), math.Abs(hips.X-line)) }
		if gap(.5) <= guideTolerance {
			g.Layout = "axisCenter"
		} else if gap(g.Reference.X) <= guideTolerance {
			g.Layout = name
		}
		eyes := candidates["eye"]
		if len(eyes) == 2 {
			q := mid(eyes[0], eyes[1])
			g.Head = &q
			g.Eyes = true
		} else {
			g.Head = single("face")
		}
		if g.Head != nil && g.Head.Y > shoulders.Y {
			g.Head = nil
			g.Eyes = false
		}
		if g.Head != nil {
			g.Target.Y = g.Head.Y
			g.Aligned = (g.Layout == "axisLeft" || g.Layout == "axisRight") && math.Abs(g.Head.X-g.Reference.X) <= guideTolerance && math.Abs(g.Head.Y-g.Reference.Y) <= guideTolerance
		}
		switch {
		case v["shot"] == "full" && 1-g.Body.To.Y < .015 && g.Body.From.Y > .12:
			g.Lesson = "footTight"
		case (g.Layout == "axisLeft" || g.Layout == "axisRight") && g.Head != nil && g.Head.Y > g.Reference.Y+.10:
			g.Lesson = "headLow"
		case g.Layout == "axisOther" && math.Abs(x-.5) > .1 && math.Abs(x-g.Reference.X) > .05 && math.Abs(x-g.Reference.X) < .11:
			g.Lesson = "axisGap"
		}
	}
	applyGuide(v, g)
	return g
}
func applyGuide(v map[string]any, g *ports.PortraitGuide) {
	if g == nil {
		return
	}
	v["portraitLayout"] = g.Layout
	if g.Aligned {
		v["portraitJoint"] = g.Layout + "On"
	}
	if g.Lesson != "" {
		v["portraitLesson"] = g.Lesson
	}
}
func guideField(id string) bool {
	return id == "portraitLayout" || id == "portraitJoint" || id == "portraitLesson"
}
