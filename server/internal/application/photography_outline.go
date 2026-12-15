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
	var a, b [128]outlinePoint
	dst := a[:0]
	for axis, t := range [4]float64{float64(x) / 10, float64(x+1) / 10, float64(y) / 10, float64(y+1) / 10} {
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
			return false
		}
		p = dst
		if axis%2 == 0 {
			dst = b[:0]
		} else {
			dst = a[:0]
		}
	}
	return math.Abs(area2(p)) > 1e-12
}

func outlineMetrics(v map[string]any, e ports.ResearchEnrichment, field string, proof *ports.PhotoEvidence) {
	paths := selectedOutlines(e)
	if len(paths) == 0 {
		return
	}
	var cells outlineCells
	line, cross := math.Inf(1), math.Inf(1)
	var lg, cg ports.OutlineGuide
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
		for _, x := range []float64{1. / 3, 2. / 3} {
			for _, y := range []float64{1. / 3, 2. / 3} {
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
					if math.Abs(a.X-x) < line {
						line = math.Abs(a.X - x)
						lg = ports.OutlineGuide{From: a, To: outlinePoint{X: x, Y: a.Y}}
					}
					if dx != 0 && (a.X-x)*(b.X-x) <= 0 {
						line = 0
						hit := outlinePoint{X: x, Y: a.Y + (x-a.X)*dy/dx}
						lg = ports.OutlineGuide{From: hit, To: hit}
					}
					f := max(0, min(1, ((x-a.X)*dx+(y-a.Y)*dy)/(dx*dx+dy*dy)))
					foot := outlinePoint{X: a.X + f*dx, Y: a.Y + f*dy}
					if d := math.Hypot(x-foot.X, y-foot.Y); d < cross {
						cross = d
						cg = ports.OutlineGuide{From: foot, To: outlinePoint{X: x, Y: y}}
					}
				}
				if inside {
					cross = 0
					hit := outlinePoint{X: x, Y: y}
					cg = ports.OutlineGuide{From: hit, To: hit}
				}
			}
		}
	}
	v["coverage"] = cells
	v["outlineLine"] = 100 * line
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
			proof.Guide = &lg
		case "outlineCross":
			proof.Guide = &cg
		}
	}
}

func validCell(s string) bool {
	return len(s) == 3 && s[0] >= '0' && s[0] <= '9' && s[1] == ':' && s[2] >= '0' && s[2] <= '9'
}
