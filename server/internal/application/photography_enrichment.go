package application

import (
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"slices"
)

// 只对已有点位做确定性算术。人工落点不产生掩码或明度测量。
func researchEnrich(v map[string]any, e ports.ResearchEnrichment) {
	enrichWithEvidence(v, e, nil)
}

// 可视化只对分页后的样本保留证据，使用分桶时完全相同的落点。
func enrichWithEvidence(v map[string]any, e ports.ResearchEnrichment, proof *ports.PhotoEvidence) {
	f := e.Frame
	accepted := func(score float64, label string) bool {
		return label == "yes" || label == "example" || (label != "no" && score >= 0.35)
	}
	snow, portrait := accepted(f.Snow, f.SnowLabel), accepted(f.Portrait, f.PortraitLabel)
	if snow && portrait {
		v["topic"] = "snow+portrait"
	} else if snow {
		v["topic"] = "snow"
	} else if portrait {
		v["topic"] = "portrait"
	}
	var anchor *ports.FramingPoint
	if e.Review != nil {
		entry := e.Review
		r := entry.Review
		v["role"] = r.Role
		v["light"] = r.Light
		if entry.Scene != "" {
			v["scene"] = entry.Scene
		}
		if len(r.Bands) == 3 {
			v["bandTop"] = r.Bands[0]
			v["bandMiddle"] = r.Bands[1]
			v["bandBottom"] = r.Bands[2]
			v["bandMean"] = (r.Bands[0] + r.Bands[1] + r.Bands[2]) / 3
		}
		deltas := []float64{}
		for _, i := range r.Picks {
			if i >= 0 && i < len(r.Objects) && r.Objects[i].Delta != nil {
				deltas = append(deltas, *r.Objects[i].Delta)
			}
		}
		if len(deltas) > 0 {
			slices.Sort(deltas)
			mid := len(deltas) / 2
			delta := deltas[mid]
			if len(deltas)%2 == 0 {
				delta = (deltas[mid-1] + delta) / 2
			}
			v["subjectDelta"] = delta
		}
		if len(r.Picks) == 1 && r.Picks[0] >= 0 && r.Picks[0] < len(r.Objects) {
			o := r.Objects[r.Picks[0]]
			anchor = &ports.FramingPoint{X: o.X, Y: o.Y}
			v["subjectArea"] = o.Area
		}
		if entry.Choice != nil {
			v["role"] = entry.Choice.Role
			delete(v, "subjectArea")
			anchor = nil
			// 只有单个落点对应唯一主体位置；组合不合成不存在的主体坐标。
			if len(entry.Choice.Points) == 1 {
				p := entry.Choice.Points[0]
				anchor = &p
			}
		}
	}
	subjectAnchor := anchor
	if f.Analysis != nil {
		a := f.Analysis
		of := func(kind string) []ports.FramingSubject {
			out := []ports.FramingSubject{}
			for _, p := range a.Points {
				if p.Kind == kind && p.X >= 0 && p.X <= 1 && p.Y >= 0 && p.Y <= 1 && p.Confidence >= 0 && p.Confidence <= 1 {
					out = append(out, p)
				}
			}
			return out
		}
		if ps := of("saliency"); len(ps) == 1 {
			v["visualX"] = ps[0].X * 100
			v["visualY"] = ps[0].Y * 100
		}
		people, faces := of("person"), of("face")
		// 人像与雪山专项继续沿用原复盘点位，不把多人的眼点混合。
		var subject *ports.FramingSubject
		if len(people) <= 1 && len(faces) <= 1 {
			for _, kind := range []string{"silhouette", "person", "face"} {
				points := of(kind)
				if len(points) == 1 {
					p := points[0]
					subject = &p
					break
				}
			}
		}
		if snow && !portrait {
			if points := of("peak"); len(points) > 0 {
				p := points[0]
				subject = &p
			}
		}
		if subject != nil {
			p := subject.FramingPoint
			anchor = &p
		}
		if len(people) > 1 || len(faces) > 1 {
			v["shot"] = "multiple"
			anchor = nil
			boxes := people
			if len(people) <= 1 {
				boxes = faces
			}
			left, top, right, bottom, count := 1.0, 1.0, 0.0, 0.0, 0
			for _, p := range boxes {
				b := p.Box
				if b == nil || b.X < 0 || b.Y < 0 || b.Width <= 0 || b.Height <= 0 || b.X+b.Width > 1+1e-7 || b.Y+b.Height > 1+1e-7 {
					continue
				}
				left = math.Min(left, b.X)
				top = math.Min(top, b.Y)
				right = math.Max(right, math.Min(1, b.X+b.Width))
				bottom = math.Max(bottom, math.Min(1, b.Y+b.Height))
				count++
			}
			if count >= 2 {
				anchor = &ports.FramingPoint{X: (left + right) / 2, Y: (top + bottom) / 2}
			}
		}
		if portrait && len(people) <= 1 && len(faces) <= 1 {
			var body *ports.FramingSubject
			for _, kind := range []string{"silhouette", "person"} {
				if ps := of(kind); len(ps) == 1 && ps[0].Box != nil {
					p := ps[0]
					body = &p
					break
				}
			}
			shot := "face_only"
			if body != nil {
				b := body.Box
				if b.X >= 0 && b.Y >= 0 && b.Width > 0 && b.Height > 0 && b.X+b.Width <= 1+1e-7 && b.Y+b.Height <= 1+1e-7 {
					bottom := math.Max(0, 1-b.Y-b.Height)
					v["bodyHeight"] = b.Height * 100
					v["spaceTop"] = b.Y * 100
					v["spaceBottom"] = bottom * 100
					shot = "figure"
					seen := func(k string) bool { return len(of(k)) > 0 }
					if b.Height <= 0.36 {
						shot = "environment"
					} else if seen("shoulders") && seen("hips") {
						if seen("knees") && seen("ankles") {
							shot = "full"
						} else if !seen("knees") && !seen("ankles") && bottom < 0.04 {
							shot = "waist"
						}
					}
				}
			}
			if len(faces) == 1 && faces[0].Box != nil && faces[0].Box.Height >= 0.33 {
				shot = "close"
			}
			v["shot"] = shot
		}
		if len(people) <= 1 && len(faces) == 1 && faces[0].Box != nil {
			b := faces[0].Box
			eyes := []ports.FramingSubject{}
			for _, p := range of("eye") {
				if p.X >= b.X && p.X <= b.X+b.Width && p.Y >= b.Y && p.Y <= b.Y+b.Height {
					eyes = append(eyes, p)
				}
			}
			if len(eyes) == 2 && math.Abs(eyes[0].X-eyes[1].X) > 0.001 {
				v["eyeLine"] = 100 * math.Abs((eyes[0].Y+eyes[1].Y)/2-1.0/3)
			}
		}
	}
	if e.Review != nil && e.Review.Choice != nil {
		anchor = nil
		if len(e.Review.Choice.Points) == 1 {
			p := e.Review.Choice.Points[0]
			anchor = &p
		}
	}
	if f.Manual != nil && f.Manual.X >= 0 && f.Manual.X <= 1 && f.Manual.Y >= 0 && f.Manual.Y <= 1 {
		anchor = f.Manual
	}
	// 主体纠正与专项构图落点独立；不能因画面里有人就替换已识别的其他主体。
	if e.Review == nil {
		subjectAnchor = anchor
	}
	if subjectAnchor != nil {
		v["subjectX"] = subjectAnchor.X * 100
		v["subjectY"] = subjectAnchor.Y * 100
	}
	if proof != nil {
		proof.Anchor = anchor
		proof.Subject = subjectAnchor
		proof.Review = e.Review != nil
		if f.Analysis != nil {
			proof.Points = f.Analysis.Points
		}
	}
	if anchor == nil {
		return
	}

	if f.Analysis == nil || f.Analysis.Width <= 0 || f.Analysis.Height <= 0 {
		return
	}
	w, h := float64(f.Analysis.Width), float64(f.Analysis.Height)
	nearest := func(x, g float64) float64 {
		if x > 0.5 {
			return 1 - g
		}
		return g
	}
	for _, rule := range []string{"thirdsLine", "thirds", "center", "golden", "goldenLine", "axis"} {
		g := 1.0 / 3
		if rule == "center" || rule == "axis" {
			g = 0.5
		}
		if rule == "golden" || rule == "goldenLine" {
			g = (3 - math.Sqrt(5)) / 2
		}
		dx, dy := anchor.X-nearest(anchor.X, g), anchor.Y-nearest(anchor.Y, g)
		distance := math.Abs(dx)
		if rule == "thirds" || rule == "center" || rule == "golden" {
			distance = math.Hypot(dx*w, dy*h) / math.Hypot(w, h)
		}
		v[rule] = distance * 100
	}
}
