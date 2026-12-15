package application

import (
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"slices"
	"strconv"
	"strings"
)

const researchMissing = "__missing"

// 分桶版本独立于模型。半开区间，最后一桶含以上；缺失永远不换成零。
var researchFields = func() []ports.ResearchField {
	out := []ports.ResearchField{}
	add := func(group, source, unit string, edges []float64, ids ...string) {
		for _, id := range ids {
			out = append(out, ports.ResearchField{ID: id, Group: group, Source: source, Unit: unit, Version: 1, Edges: edges})
		}
	}
	add("habits", "exif", "mm", []float64{0, 16, 24, 35, 50, 70, 100, 135, 200, 300, 600}, "focal")
	out = append(out, ports.ResearchField{ID: "equivalentFocal", Group: "habits", Source: "unavailable", Unit: "mm", Version: 1, Unavailable: true})
	out = append(out, ports.ResearchField{ID: "subjectBrightness", Group: "light", Source: "unavailable", Unit: "L*", Version: 1, Unavailable: true})
	add("habits", "exif", "f", []float64{0, 1.4, 2, 2.8, 4, 5.6, 8, 11, 16, 22}, "aperture")
	add("habits", "exif", "s", []float64{0, 1.0 / 4000, 1.0 / 2000, 1.0 / 1000, 1.0 / 500, 1.0 / 250, 1.0 / 125, 1.0 / 60, 1.0 / 30, 1.0 / 15, 1.0 / 8, 1.0 / 4, 0.5, 1, 2, 4, 8, 30}, "shutter")
	add("habits", "exif", "ISO", []float64{0, 100, 200, 400, 800, 1600, 3200, 6400, 12800, 25600}, "iso")
	add("habits", "capture", "EV", []float64{-100, -3, -2, -1, -0.333334, 0.333334, 1, 2, 3}, "ev")
	add("habits", "capture", "K", []float64{0, 2500, 3200, 4000, 5000, 6000, 7500, 10000}, "temperature")
	add("habits", "capture", "", nil, "wb", "focus", "metering")
	add("context", "exif", "", nil, "camera", "lens", "year", "month", "hour", "rating", "favorite")
	add("context", "framing", "", nil, "topic", "scene", "role", "light")
	add("composition", "review", "%", []float64{0, 10, 20, 30, 40, 50, 60, 70, 80, 90}, "subjectX", "subjectY", "subjectArea", "bodyHeight", "spaceTop", "spaceBottom")
	add("composition", "framing", "%", []float64{0, 10, 20, 30, 40, 50, 60, 70, 80, 90}, "visualX", "visualY")
	add("composition", "framing", "", nil, "shot")
	add("composition", "framing", "%", []float64{0, 1, 2, 3, 5, 10, 20, 30, 50}, "thirdsLine", "thirds", "center", "golden", "goldenLine", "eyeLine", "axis")
	add("light", "review", "L*", []float64{0, 10, 20, 30, 40, 50, 60, 70, 80, 90}, "bandMean", "bandTop", "bandMiddle", "bandBottom")
	add("light", "review", "ΔL*", []float64{-100, -40, -20, -10, 0, 10, 20, 40}, "subjectDelta")
	add("light", "histogram", "%", []float64{0, 0.01, 0.1, 0.5, 1, 2, 5, 10, 20, 50}, "black", "white")
	add("light", "histogram", "0–255", []float64{0, 26, 52, 78, 104, 130, 156, 182, 208, 234}, "brightness")
	add("context", "histogram", "", nil, "histogramSource", "histogramSpace", "histogramVersion")
	add("composition", "review", "%", []float64{0, 0.000001, 1, 3, 5, 10, 20, 30}, "outlineLine", "outlineCross")
	add("composition", "review", "%", []float64{0, 5, 10, 15, 20, 30, 40, 50, 60, 70, 80, 90}, "marginLeft", "marginRight", "marginTop", "marginBottom")
	add("composition", "review", "", nil, "placement", "portraitPattern", "portraitLayout", "portraitJoint", "portraitLesson")
	add("composition", "review", "", nil, thirdFields[:]...)
	return out
}()

func researchField(id string) (ports.ResearchField, bool) {
	for _, f := range researchFields {
		if f.ID == id {
			return f, true
		}
	}
	return ports.ResearchField{}, false
}
func researchNumber(v any) (float64, bool) {
	n, ok := v.(float64)
	return n, ok && !math.IsNaN(n) && !math.IsInf(n, 0)
}
func researchBucket(field string, v any) string {
	if v == nil {
		return researchMissing
	}
	f, _ := researchField(field)
	if len(f.Edges) > 0 {
		n, ok := researchNumber(v)
		if !ok {
			return researchMissing
		}
		for i := len(f.Edges) - 1; i >= 0; i-- {
			if n >= f.Edges[i] {
				return strconv.Itoa(i)
			}
		}
		return researchMissing
	}
	switch x := v.(type) {
	case string:
		if x != "" {
			return x
		}
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			return strconv.FormatFloat(x, 'f', -1, 64)
		}
	}
	return researchMissing
}
func researchMatches(v map[string]any, filters []ports.ResearchFilter, inclusive bool) bool {
	for _, f := range filters {
		if f.Field == "coverage" {
			cells, ok := v["coverage"].(outlineCells)
			if !ok || !validCell(f.Bucket) || !cells[int(f.Bucket[2]-'0')*10+int(f.Bucket[0]-'0')] {
				return false
			}
			continue
		}
		if f.Field == "portraitZone" {
			zones, _ := v[f.Field].([]string)
			if !slices.Contains(zones, f.Bucket) {
				return false
			}
			continue
		}
		if f.Field == "focalRange" || f.Field == "eqRange" {
			a, b, valid := zoomBounds(f.Bucket)
			n, ok := researchNumber(v[f.Field])
			if !ok || !valid || n < a || n > b {
				return false
			}
			continue
		}
		actual := researchBucket(f.Field, v[f.Field])
		if inclusive && f.Field == "topic" && actual == "snow+portrait" && (f.Bucket == "snow" || f.Bucket == "portrait") {
			continue
		}
		if actual != f.Bucket {
			return false
		}
	}
	return true
}
func researchShutter(s string) any {
	// 与现有 HasCaptureExposure 采用同一合法格式。
	s = strings.TrimSpace(s)
	parts := strings.Split(s, "/")
	if len(parts) > 2 {
		return nil
	}
	n, err := strconv.ParseFloat(parts[0], 64)
	if err != nil {
		return nil
	}
	if len(parts) == 2 {
		d, e := strconv.ParseFloat(parts[1], 64)
		if e != nil || d <= 0 {
			return nil
		}
		n /= d
	}
	if n <= 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return n
}
