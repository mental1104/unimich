package application

import (
	"math"
	"slices"
	"strings"

	"github.com/mental1104/immich/server/internal/ports"
)

// 优先用人体框。只有姿态缺失才考虑单个人形轮廓，人工选择始终优先。
func scenicCandidate(e ports.ResearchEnrichment, portrait bool) *ports.PortraitGuide {
	a := e.Frame.Analysis
	if a == nil || e.Frame.PortraitLabel == "no" || e.Frame.Manual != nil || e.Review != nil && e.Review.Choice != nil {
		return nil
	}
	left, top, right, bottom := 1., 1., 0., 0.
	extend := func(x, y float64) {
		left = math.Min(left, x)
		top = math.Min(top, y)
		right = math.Max(right, x)
		bottom = math.Max(bottom, y)
	}
	people, faces := 0, 0
	for _, p := range a.Points {
		if p.Kind == "face" {
			faces++
		}
		if p.Kind != "person" {
			continue
		}
		b := p.Box
		if b == nil || b.Width <= 0 || b.Height <= 0 || p.Confidence < .5 {
			return nil
		}
		people++
		extend(b.X, b.Y)
		extend(b.X+b.Width, b.Y+b.Height)
	}
	source := "pose"
	switch {
	case people == 0:
		if faces > 1 || e.Review == nil {
			return nil
		}
		source = "outline"
		found := false
		for _, o := range e.Review.Review.Objects {
			if o.ClassID != 0 {
				continue
			}
			if found || o.Score < .5 || len(o.Outline) < 3 {
				return nil
			}
			found = true
			for _, p := range o.Outline {
				extend(p.X, p.Y)
			}
		}
	case people > 1:
		source = "group"
	case !portrait || faces > 1:
		return nil
	}
	size := math.Max(right-left, bottom-top)
	if right <= left || bottom <= top || left <= .005 || top <= .005 || right >= .995 || bottom >= .985 || size > 1.0/3 {
		return nil
	}
	g := &ports.PortraitGuide{Source: source, Body: ports.OutlineGuide{From: ports.FramingPoint{X: left, Y: top}, To: ports.FramingPoint{X: right, Y: bottom}}}
	pointGuide(g)
	if source == "group" {
		g.Scale = "group"
	}
	return g
}

func pointGuide(g *ports.PortraitGuide) {
	b := g.Body
	g.Point = true
	g.Scale = "environment"
	if math.Max(b.To.X-b.From.X, b.To.Y-b.From.Y) <= staffageHeight+1e-9 {
		g.Scale = "staffage"
	}
	x, y := (b.From.X+b.To.X)/2, (b.From.Y+b.To.Y)/2
	g.Target = ports.FramingPoint{X: x, Y: y}
	ix, iy := 0, 0
	if x > .5 {
		ix = 1
	}
	if y > .5 {
		iy = 1
	}
	g.Reference = ports.FramingPoint{X: float64(ix+1) / 3, Y: float64(iy+1) / 3}
	dx, dy := math.Abs(x-g.Reference.X), math.Abs(y-g.Reference.Y)
	gap := math.Max(dx, dy)
	add := func(s string) { g.Patterns = append(g.Patterns, s) }
	g.Layout = "pointOther"
	switch {
	case gap <= .08+1e-9:
		g.Layout = [4]string{"pointTL", "pointTR", "pointBL", "pointBR"}[2*iy+ix]
		if gap <= guideTolerance+1e-9 {
			add("pointExact")
		} else {
			add("pointNatural")
		}
	case math.Abs(x-.5) <= guideTolerance && math.Abs(y-.5) <= guideTolerance:
		g.Layout = "pointCenter"
	case gap <= .12+1e-9 && dx > .08 && dy > .08:
		g.Lesson = "pointGap"
	}
	if dx <= .08+1e-9 {
		add([2]string{"pointLeft", "pointRight"}[ix])
		if y > 2.0/3 {
			add("pointLow")
		}
	}
	if dy <= .08+1e-9 {
		add([2]string{"pointUpper", "pointLower"}[iy])
	}
	if math.Abs(x-.5) <= guideTolerance {
		add("pointMid")
		if y > 2.0/3 {
			add("pointMidLow")
		}
	}
	if g.Source == "outline" {
		add("pointOutline")
	}
}

func portraitGuide(v map[string]any, e ports.ResearchEnrichment) *ports.PortraitGuide {
	portrait := v["topic"] == "portrait" || v["topic"] == "snow+portrait"
	g := bodyGuide(v, e)
	if g != nil && g.Point {
		g.Source = "pose"
	} else if s := scenicCandidate(e, portrait); s != nil {
		if !portrait {
			if v["topic"] == "snow" {
				v["topic"] = "snow+portrait"
			} else {
				v["topic"] = "portrait"
			}
		}
		if g == nil {
			g = s
		} else {
			g.Scenic = s
		}
	}
	if g != nil && g.Point {
		v["shot"] = g.Scale
	}
	applyGuide(v, g)
	return g
}

// 全身与环境人像允许重叠。先确定查询所用的构图，再匹配位置和复盘条件。
func requestedGuide(g *ports.PortraitGuide, filters []ports.ResearchFilter) *ports.PortraitGuide {
	if g == nil || g.Scenic == nil {
		return g
	}
	for _, f := range filters {
		if f.Field == "shot" && f.Bucket == g.Scenic.Scale || f.Field == "portraitPattern" || f.Field == "portraitLayout" && strings.HasPrefix(f.Bucket, "point") {
			return g.Scenic
		}
	}
	return g
}
func selectGuide(v map[string]any, g *ports.PortraitGuide, filters []ports.ResearchFilter) {
	delete(v, "portraitLesson")
	delete(v, "portraitJoint")
	delete(v, "portraitPattern")
	applyGuide(v, g)
	if g == nil || !g.Point {
		return
	}
	for _, f := range filters {
		if f.Field == "shot" && f.Bucket == g.Scale {
			v["shot"] = g.Scale
		}
		if f.Field == "portraitPattern" && slices.Contains(g.Patterns, f.Bucket) {
			v["portraitPattern"] = f.Bucket
		}
	}
}
