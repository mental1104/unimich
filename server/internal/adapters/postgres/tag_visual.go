package postgres

import (
	"github.com/mental1104/immich/server/internal/domain"
	"math"
	"sort"
	"strings"
	"unicode"
)

type visualSample struct {
	id, day string
	vector  []float32
	terms   []string
}

func cosineUnit(a, b []float32) float64 {
	var dot float32
	for i, x := range a {
		dot += x * b[i]
	}
	return float64(dot)
}
func normalizeVisual(v []float32) bool {
	length := math.Sqrt(cosineUnit(v, v))
	if length <= 0 || math.IsNaN(length) || math.IsInf(length, 0) {
		return false
	}
	for i := range v {
		v[i] /= float32(length)
	}
	return true
}

// 从同图出现的跨类视觉词中挖掘组合，以组内最具代表性的图为中心去掉离群样本。
func mineVisual(samples []visualSample) []domain.DiscoveredTag {
	vocab := map[string]domain.Concept{}
	for _, c := range domain.Concepts {
		if c.Category != "people" {
			vocab[c.ID] = c
		}
	}
	groups := map[string][]visualSample{}
	for _, s := range samples {
		if !normalizeVisual(s.vector) {
			continue
		}
		for i, x := range s.terms {
			a, ok := vocab[x]
			if !ok {
				continue
			}
			for _, y := range s.terms[i+1:] {
				b, ok := vocab[y]
				if !ok || a.Category == b.Category {
					continue
				}
				name := min(a.ZH, b.ZH) + " · " + max(a.ZH, b.ZH)
				groups[name] = append(groups[name], s)
			}
		}
	}
	var result []domain.DiscoveredTag
	for name, g := range groups {
		if len(g) < 6 {
			continue
		}
		center := make([]float32, len(g[0].vector))
		for _, s := range g {
			for i, v := range s.vector {
				center[i] += v
			}
		}
		if !normalizeVisual(center) {
			continue
		}
		sort.SliceStable(g, func(i, j int) bool { return cosineUnit(center, g[i].vector) > cosineUnit(center, g[j].vector) })
		days := map[string]bool{}
		var ids []string
		var score float64
		for _, s := range g {
			similarity := cosineUnit(s.vector, g[0].vector)
			if similarity < 0.6 || days[s.day] {
				continue
			}
			days[s.day] = true
			ids = append(ids, s.id)
			score += similarity
			if len(ids) == 12 {
				break
			}
		}
		if len(ids) >= 5 {
			result = append(result, domain.DiscoveredTag{Name: name, Samples: ids, Days: len(days), Similarity: int(math.Round(score * 100 / float64(len(ids))))})
		}
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.Days != b.Days {
			return a.Days > b.Days
		}
		if a.Similarity != b.Similarity {
			return a.Similarity > b.Similarity
		}
		return a.Name < b.Name
	})
	return result[:min(24, len(result))]
}

func discoveryKey(name string) string {
	parts := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for i, p := range parts {
		if c, ok := domain.LookupConcept(p); ok {
			parts[i] = c.ZH
		}
	}
	return strings.Join(parts, "")
}
func seenDiscovery(c domain.DiscoveredTag, names map[string]bool, sets []map[string]bool) bool {
	parts := strings.Split(c.Name, " · ")
	if names[discoveryKey(c.Name)] || names[discoveryKey(parts[1]+" "+parts[0])] {
		return true
	}
	for _, set := range sets {
		hits := 0
		for _, id := range c.Samples {
			if set[id] {
				hits++
			}
		}
		if hits*5 >= 4*len(c.Samples) && hits*5 >= 4*len(set) {
			return true
		}
	}
	return false
}
