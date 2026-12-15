package application

import (
	"math"

	"github.com/mental1104/immich/server/internal/ports"
)

// 九种布局以两条三分线和中轴之间的中点为界。用轮廓在四个外侧区域内的
// 面积占比决定方向，不用外接框、单一中心点或交点命中替代主体分布。
func subjectPlacement(paths [][]outlinePoint, analysis *ports.FramingAnalysis) (string, *ports.OutlineGuide) {
	var result string
	var axis *ports.OutlineGuide
	for _, p := range paths {
		if len(paths) > 1 {
			analysis = nil
		}
		bucket, guide := placementForPath(p, analysis)
		if result != "" && result != bucket {
			return "transition", nil
		}
		result, axis = bucket, guide
	}
	return result, axis
}

func placementForPath(p []outlinePoint, analysis *ports.FramingAnalysis) (string, *ports.OutlineGuide) {
	const edge = 5.0 / 12
	total := math.Abs(area2(p))
	var shares [4]float64
	for i, b := range [4][4]float64{{0, edge, 0, 1}, {1 - edge, 1, 0, 1}, {0, 1, 0, edge}, {0, 1, 1 - edge, 1}} {
		shares[i] = clippedArea2(p, b) / total
	}
	// 只使用当前轮廓内唯一且可信的标志，避免拿背景人物的脸修正前景。
	var axis *ports.OutlineGuide
	if analysis != nil {
		unique := func(kind string) (outlinePoint, bool) {
			var point outlinePoint
			found := false
			for _, v := range analysis.Points {
				if v.Kind != kind || v.Confidence < .35 || !insideOutline(p, v.FramingPoint) {
					continue
				}
				if found {
					return outlinePoint{}, false
				}
				point, found = v.FramingPoint, true
			}
			return point, found
		}
		shoulder, s := unique("shoulders")
		hip, h := unique("hips")
		face, f := unique("face")
		if s && h && hip.Y > shoulder.Y {
			axis = &ports.OutlineGuide{From: shoulder, To: hip}
		}
		for i, value := range shares {
			support := func(q outlinePoint) float64 {
				x := q.X
				if i >= 2 {
					x = q.Y
				}
				if i%2 == 1 {
					x = 1 - x
				}
				return min(1, max(0, .5+(edge-x)/.08))
			}
			// 横向优先考虑肩髋轴。纵向仍以整个人物的分布为主，避免脸把全身拉到上方。
			if axis != nil {
				weight := .40
				if i >= 2 {
					weight = .15
				}
				value = value*(1-weight) + weight*(support(shoulder)+support(hip))/2
			}
			if f {
				value = .9*value + .1*support(face)
			}
			shares[i] = value
		}
	}
	direction := func(a, b float64) int {
		switch {
		case a >= .58:
			return 0
		case b >= .58:
			return 2
		case a <= .42 && b <= .42:
			return 1
		default:
			return -1
		}
	}
	x, y := direction(shares[0], shares[1]), direction(shares[2], shares[3])
	if x < 0 || y < 0 {
		return "transition", axis
	}
	return [9]string{"topLeft", "topCenter", "topRight", "middleLeft", "center", "middleRight", "bottomLeft", "bottomCenter", "bottomRight"}[3*y+x], axis
}

func insideOutline(path []outlinePoint, q outlinePoint) bool {
	inside := false
	a := path[len(path)-1]
	for _, b := range path {
		if (a.Y > q.Y) != (b.Y > q.Y) && q.X < a.X+(q.Y-a.Y)*(b.X-a.X)/(b.Y-a.Y) {
			inside = !inside
		}
		a = b
	}
	return inside
}
