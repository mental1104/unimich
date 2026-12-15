package application

import (
	"math"
	"strconv"
	"strings"

	"github.com/mental1104/immich/server/internal/ports"
)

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
	if old, ok := s.covers[bucket]; !ok || s.ranks[p.ID] < s.ranks[old.ID] || s.ranks[p.ID] == s.ranks[old.ID] && p.ID < old.ID {
		s.covers[bucket] = ports.FramingKey{ID: p.ID, Version: p.Version}
	}
}

type portraitSummary struct {
	facets map[string]map[string]int
	covers map[string]ports.FramingKey
	ranks  map[string]uint64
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
	for _, k := range g.Zones() {
		s.add("portraitZone", k, p)
	}
}
