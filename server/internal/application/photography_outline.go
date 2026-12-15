package application

import (
	"context"
	"math"

	"github.com/mental1104/immich/server/internal/ports"
)

type outlinePoint = ports.FramingPoint
type outlineCells [100]bool

func readResearchBatch(ctx context.Context, r ports.ResearchReader, owner string, keys []ports.FramingKey, outlines bool) (map[string]ports.ResearchEnrichment, error) {
	if x, ok := r.(interface {
		OutlineBatch(context.Context, string, []ports.FramingKey) (map[string]ports.ResearchEnrichment, error)
	}); ok && outlines {
		return x.OutlineBatch(ctx, owner, keys)
	}
	return r.Batch(ctx, owner, keys)
}

func cellID(i int) string { return string([]byte{'0' + byte(i%10), ':', '0' + byte(i/10)}) }

func selectedOutlines(e ports.ResearchEnrichment) [][]outlinePoint {
	if e.Review == nil || e.Review.Choice != nil {
		return nil
	}
	r := e.Review.Review
	if r.Role != "single" && r.Role != "group" {
		return nil
	}
	var paths [][]outlinePoint
	for _, i := range r.Picks {
		if i < 0 || i >= len(r.Objects) {
			return nil
		}
		p := r.Objects[i].Outline
		if len(p) < 3 || math.Abs(area2(p)) < 1e-12 {
			return nil
		}
		paths = append(paths, p)
	}
	return paths
}
func area2(p []outlinePoint) float64 {
	var a float64
	for i, b := range p {
		c := p[(i+1)%len(p)]
		a += b.X*c.Y - b.Y*c.X
	}
	return a
}

// 裁到单格后要求正面积，避免仅与格线接触就计入邻格。多个主体的覆盖取并集。
func overlapsCell(p []outlinePoint, x, y int) bool {
	return clippedArea2(p, [4]float64{float64(x) / 10, float64(x+1) / 10, float64(y) / 10, float64(y+1) / 10}) > 1e-12
}
func clippedArea2(p []outlinePoint, bounds [4]float64) float64 {
	var a, b [128]outlinePoint
	dst := a[:0]
	for axis, t := range bounds {
		diff := func(v outlinePoint) float64 {
			d := v.X - t
			if axis >= 2 {
				d = v.Y - t
			}
			if axis%2 == 1 {
				return -d
			}
			return d
		}
		last := p[len(p)-1]
		u := diff(last)
		for _, next := range p {
			v := diff(next)
			if (u < 0) != (v < 0) {
				f := u / (u - v)
				dst = append(dst, outlinePoint{X: last.X + f*(next.X-last.X), Y: last.Y + f*(next.Y-last.Y)})
			}
			if v >= 0 {
				dst = append(dst, next)
			}
			last, u = next, v
		}
		if len(dst) < 3 {
			return 0
		}
		p = dst
		if axis%2 == 0 {
			dst = b[:0]
		} else {
			dst = a[:0]
		}
	}
	return math.Abs(area2(p))
}

var thirdFields = [...]string{"thirdLeft", "thirdRight", "thirdTop", "thirdBottom"}

type thirdRelation struct {
	gap           float64
	guide         ports.OutlineGuide
	first, second bool
}

// 各主体分开求交，避免跨过两个人之间空白的线也被计为相交。
func (r *thirdRelation) edge(a, b outlinePoint, line float64, horizontal bool) {
	if horizontal {
		a.X, a.Y = a.Y, a.X
		b.X, b.Y = b.Y, b.X
	}
	if (a.X-line)*(b.X-line) <= 0 {
		if a.X != b.X {
			a.Y += (line - a.X) * (b.Y - a.Y) / (b.X - a.X)
		}
		a.X = line
	}
	d := math.Abs(a.X - line)
	if d >= r.gap {
		return
	}
	r.gap = d
	t := outlinePoint{X: line, Y: a.Y}
	if horizontal {
		a.X, a.Y = a.Y, a.X
		t.X, t.Y = t.Y, t.X
	}
	r.guide = ports.OutlineGuide{From: a, To: t}
}
func (r thirdRelation) category(i int) string {
	switch {
	case r.first && r.second:
		return "both"
	case r.first:
		return [4]string{"topLeft", "topRight", "topLeft", "bottomLeft"}[i]
	case r.second:
		return [4]string{"bottomLeft", "bottomRight", "topRight", "bottomRight"}[i]
	case r.gap <= 1e-10:
		return "line"
	case r.gap <= .05+1e-10:
		return "near"
	default:
		return "far"
	}
}

func outlineMetrics(v map[string]any, e ports.ResearchEnrichment, field string, proof *ports.PhotoEvidence) {
	paths := selectedOutlines(e)
	if len(paths) == 0 {
		return
	}
	placement, axis := subjectPlacement(paths, e.Frame.Analysis)
	v["placement"] = placement
	if proof != nil && field == "placement" {
		proof.Guide = axis
	}
	var cells outlineCells
	cross := math.Inf(1)
	var lines [4]thirdRelation
	for i := range lines {
		lines[i].gap = math.Inf(1)
	}
	var cg ports.OutlineGuide
	margins := [4]float64{1, 1, 1, 1}
	var mg [4]ports.OutlineGuide
	for _, p := range paths {
		minX, minY, maxX, maxY := 1., 1., 0., 0.
		for _, a := range p {
			minX, minY, maxX, maxY = min(minX, a.X), min(minY, a.Y), max(maxX, a.X), max(maxY, a.Y)
			for i, d := range [4]float64{a.X, 1 - a.X, a.Y, 1 - a.Y} {
				if d < margins[i] {
					margins[i] = d
					t := a
					if i < 2 {
						t.X = float64(i)
					} else {
						t.Y = float64(i - 2)
					}
					mg[i] = ports.OutlineGuide{From: a, To: t}
				}
			}
		}
		if field == "" || field == "coverage" {
			for y := int(10 * minY); y < 10 && float64(y)/10 < maxY; y++ {
				for x := int(10 * minX); x < 10 && float64(x)/10 < maxX; x++ {
					k := 10*y + x
					cells[k] = cells[k] || overlapsCell(p, x, y)
				}
			}
		}
		for ix, x := range []float64{1. / 3, 2. / 3} {
			for iy, y := range []float64{1. / 3, 2. / 3} {
				boundary := false
				inside := false
				for i, a := range p {
					b := p[(i+1)%len(p)]
					dx, dy := b.X-a.X, b.Y-a.Y
					if dx == 0 && dy == 0 {
						continue
					}
					if (a.Y > y) != (b.Y > y) && x < a.X+(y-a.Y)*dx/dy {
						inside = !inside
					}
					if iy == 0 {
						lines[ix].edge(a, b, x, false)
					}
					if ix == 0 {
						lines[2+iy].edge(a, b, y, true)
					}
					f := max(0, min(1, ((x-a.X)*dx+(y-a.Y)*dy)/(dx*dx+dy*dy)))
					foot := outlinePoint{X: a.X + f*dx, Y: a.Y + f*dy}
					d := math.Hypot(x-foot.X, y-foot.Y)
					boundary = boundary || d <= 1e-10
					if d < cross {
						cross = d
						cg = ports.OutlineGuide{From: foot, To: outlinePoint{X: x, Y: y}}
					}
				}
				if inside || boundary {
					if iy == 0 {
						lines[ix].first = true
					} else {
						lines[ix].second = true
					}
					if ix == 0 {
						lines[2+iy].first = true
					} else {
						lines[2+iy].second = true
					}
					cross = 0
					hit := outlinePoint{X: x, Y: y}
					cg = ports.OutlineGuide{From: hit, To: hit}
				}
			}
		}
	}
	v["coverage"] = cells
	nearest := lines[0]
	if lines[1].gap < nearest.gap {
		nearest = lines[1]
	}
	v["outlineLine"] = 100 * nearest.gap
	for i, key := range thirdFields {
		v[key] = lines[i].category(i)
		if proof != nil && field == key {
			proof.Guide = &lines[i].guide
		}
	}
	v["outlineCross"] = 100 * cross / math.Sqrt2
	for i, key := range []string{"marginLeft", "marginRight", "marginTop", "marginBottom"} {
		v[key] = 100 * margins[i]
		if proof != nil && field == key {
			proof.Guide = &mg[i]
		}
	}
	if proof != nil {
		proof.Outlines = paths
		switch field {
		case "outlineLine":
			proof.Guide = &nearest.guide
		case "outlineCross":
			proof.Guide = &cg
		}
	}
}

func validCell(s string) bool {
	return len(s) == 3 && s[0] >= '0' && s[0] <= '9' && s[1] == ':' && s[2] >= '0' && s[2] <= '9'
}
