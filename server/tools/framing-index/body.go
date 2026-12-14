package main

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"sort"
	"strings"
	"time"
)

const bodyRevision = 1

// 旧版工具忽略未知参数，空 points 无法据此判定是否执行身体分析。
func checkBodyCLI(ctx context.Context, bin string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--body-version").Output()
	if err != nil || strings.TrimSpace(string(out)) != "1" {
		return errors.New("unsupported body vision protocol")
	}
	return nil
}

type bodyBox struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func (b *bodyBox) contains(p detection) bool {
	return b != nil && b.X >= 0 && b.Y >= 0 && b.Width > 0 && b.Height > 0 && b.X+b.Width <= 1.000001 && b.Y+b.Height <= 1.000001 &&
		p.X >= b.X && p.X <= b.X+b.Width && p.Y >= b.Y && p.Y <= b.Y+b.Height
}

func bodySource(frame visionResult) (person, face *detection, ok bool) {
	for _, p := range frame.Points {
		switch p.Kind {
		case "person":
			if person != nil || p.Confidence < .60 || !p.Box.contains(p) {
				return nil, nil, false
			}
			person = &p
		case "face":
			if face != nil || p.Confidence < .55 || !p.Box.contains(p) {
				return nil, nil, false
			}
			face = &p
		}
	}
	if person != nil && face != nil && !person.Box.contains(*face) {
		return nil, nil, false
	}
	return person, face, person != nil || face != nil
}

func bodyCandidates(rows map[string]*asset) []*asset {
	var q []*asset
	now := time.Now().Unix()
	for _, a := range rows {
		if a.Analysis == "" || a.portraitRejected || (!a.portraitConfirmed && a.Portrait < .65) || a.BodyRevision >= bodyRevision || a.BodyAttempts >= 3 || a.BodyNext > now {
			continue
		}
		r, ok := readResult([]byte(a.Analysis))
		if !ok {
			continue
		}
		if _, _, ok = bodySource(r); ok {
			q = append(q, a)
		}
	}
	sort.Slice(q, func(i, j int) bool {
		a, b := q[i], q[j]
		if a.portraitConfirmed != b.portraitConfirmed {
			return a.portraitConfirmed
		}
		if a.Portrait != b.Portrait {
			return a.Portrait > b.Portrait
		}
		return a.ID < b.ID
	})
	return q
}

func bodyFailure(a *asset) {
	a.BodyAttempts++
	a.BodyNext = time.Now().Add(time.Duration(a.BodyAttempts*a.BodyAttempts) * time.Minute).Unix()
}

var jointKinds = []string{"shoulders", "hips", "knees", "ankles"}

func isBodyPoint(kind string) bool {
	switch kind {
	case "silhouette", "shoulders", "hips", "knees", "ankles":
		return true
	}
	return false
}

func alignedBoxes(a, b *bodyBox) bool {
	w := min(a.X+a.Width, b.X+b.Width) - max(a.X, b.X)
	h := min(a.Y+a.Height, b.Y+b.Height) - max(a.Y, b.Y)
	intersection := w * h
	return w > 0 && h > 0 && intersection >= .45*max(a.Width*a.Height, b.Width*b.Height)
}

// 形状错误交给有界重试。多义或遮挡的姿态不写入，不把缺乏证据当作任务失败。
func mergeBody(old string, result visionResult) (string, bool) {
	frame, ok := readResult([]byte(old))
	if !ok || frame.Width != result.Width || frame.Height != result.Height || len(result.Points) > 5 {
		return old, false
	}
	person, face, single := bodySource(frame)
	if !single || len(result.Points) == 0 {
		return old, true
	}
	body := map[string]detection{}
	for _, p := range result.Points {
		if !isBodyPoint(p.Kind) || body[p.Kind].Kind != "" || !(p.X >= 0 && p.X <= 1 && p.Y >= 0 && p.Y <= 1 && p.Confidence >= .5 && p.Confidence <= 1) {
			return old, false
		}
		if p.Kind == "silhouette" {
			if !p.Box.contains(p) || p.Confidence < .6 {
				return old, false
			}
			if person != nil && !alignedBoxes(person.Box, p.Box) || face != nil && !p.Box.contains(*face) {
				return old, true
			}
		} else if p.Box != nil {
			return old, false
		}
		body[p.Kind] = p
	}
	// 关节点须落在同一人的轮廓框中。无掩码时仅接受有原人框的姿态。
	bounds := body["silhouette"].Box
	if bounds == nil {
		if person == nil {
			return old, true
		}
		bounds = person.Box
	}
	lastY := -1.0
	if face != nil {
		lastY = face.Y
	}
	for _, kind := range jointKinds {
		if p, exists := body[kind]; exists {
			if p.Y <= lastY || !bounds.contains(p) {
				for _, name := range jointKinds {
					delete(body, name)
				}
				break
			}
			lastY = p.Y
		}
	}
	if len(body) == 0 {
		return old, true
	}
	var src struct {
		Width  int               `json:"width"`
		Height int               `json:"height"`
		Points []json.RawMessage `json:"points"`
	}
	if json.Unmarshal([]byte(old), &src) != nil {
		return old, false
	}
	points := src.Points[:0]
	for i, p := range frame.Points {
		if !isBodyPoint(p.Kind) {
			points = append(points, src.Points[i])
		}
	}
	for _, p := range result.Points {
		if _, ok := body[p.Kind]; !ok {
			continue
		}
		raw, err := json.Marshal(p)
		if err != nil {
			return old, false
		}
		points = append(points, raw)
	}
	if len(points) > 24 {
		return old, true
	}
	src.Points = points
	raw, err := json.Marshal(src)
	if err != nil || len(raw) > 32768 {
		return old, false
	}
	return string(raw), true
}
