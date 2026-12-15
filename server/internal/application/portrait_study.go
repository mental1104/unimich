package application

import (
	"math"
	"strconv"
	"strings"

	"github.com/mental1104/immich/server/internal/ports"
)

// 站位沿用肩髋中轴或点景中心。头部高度只参与原来的头部复盘。
func portraitZones(g *ports.PortraitGuide) []string {
	x, y := g.Target.X, g.Target.Y
	if g.Axis != nil && !g.Point {
		y = (g.Axis.From.Y + g.Axis.To.Y) / 2
	}
	cell := func(n int) string {
		return strconv.Itoa(min(n-1, max(0, int(y*float64(n))))*n + min(n-1, max(0, int(x*float64(n)))))
	}
	zones := []string{"grid" + cell(3), "heat" + cell(10)}
	switch {
	case x < .2:
		zones = append(zones, "farLeft")
	case x > .8:
		zones = append(zones, "farRight")
	}
	for i, a := range []float64{.38196601125, .61803398875} {
		if math.Abs(x-a) <= guideTolerance {
			zones = append(zones, "gold"+strconv.Itoa(i))
			for j, b := range []float64{.38196601125, .61803398875} {
				if math.Abs(y-b) <= guideTolerance {
					zones = append(zones, "cross"+strconv.Itoa(j*2+i))
				}
			}
		}
	}
	return zones
}

func zoomBounds(value string) (float64, float64, bool) {
	a, b, ok := strings.Cut(value, ":")
	lo, e := strconv.ParseFloat(a, 64)
	hi, f := strconv.ParseFloat(b, 64)
	return lo, hi, ok && e == nil && f == nil && lo > 0 && hi >= lo && hi <= 100000
}

// 仅按已登记的画幅估算，未知和中画幅缺少可用的统一倍率。
func zoomValues(v map[string]any, cameras registered) {
	n, ok := researchNumber(v["focal"])
	if !ok || n <= 0 {
		return
	}
	v["focalRange"] = n
	model, _ := v["camera"].(string)
	factor := 0.
	switch cameras[model].Format {
	case "full":
		factor = 1
	case "aps":
		factor = 1.5
	case "mft":
		factor = 2
	}
	if factor != 0 {
		v["eqRange"] = math.Round(n*factor*1000) / 1000
	}
}

func (s *portraitSummary) add(field, bucket string, p ports.ResearchPhoto) {
	if bucket == "" {
		return
	}
	counts := s.facets[field]
	if counts == nil {
		counts = map[string]int{}
		s.facets[field] = counts
	}
	counts[bucket]++
	if field == "focalRange" || field == "eqRange" || field == "portraitLens" {
		return
	}
	if old, ok := s.covers[bucket]; !ok || p.ID < old.ID {
		s.covers[bucket] = ports.FramingKey{ID: p.ID, Version: p.Version}
	}
}

type portraitSummary struct {
	facets map[string]map[string]int
	covers map[string]ports.FramingKey
}

func (s *portraitSummary) collect(g *ports.PortraitGuide, p ports.ResearchPhoto) {
	s.add("portraitLayout", g.Layout, p)
	s.add("portraitLesson", g.Lesson, p)
	if g.Aligned {
		s.add("portraitJoint", g.Layout+"On", p)
	}
	for _, k := range g.Patterns {
		s.add("portraitPattern", k, p)
	}
	for _, k := range portraitZones(g) {
		s.add("portraitZone", k, p)
	}
}
