package capture

import (
	"strconv"
	"strings"
)

const (
	canonInFocus   = "Canon:AFPointsInFocus"
	maxCanonPoints = 143 // 已验证的 EOS 机身中最大的 AFInfo 数组容量
)

var canonAreas = labels{"face + tracking": "face_tracking", "auto": "auto", "single-point af": "single"}

// 7D II 的部分转存副本丢失了 AFInfo，仍会解出错位的镜头距离。仅接受已核验的 65 点布局。
func canon65[T any](read extractFunc[T]) extractFunc[T] {
	return func(t values) *T {
		if t["Canon:NumAFPoints"] != "65" || t["Canon:ValidAFPoints"] != "65" {
			return nil
		}
		return read(t)
	}
}

func canonFocusMode(s string) string {
	return focusModes.keep(strings.TrimSuffix(strings.ToLower(s), " (live view)"))
}

func canonStabilization(s string) string {
	switch s {
	case "On (2)":
		return "on"
	case "Off (2)":
		return "off"
	}
	return stabilization.keep(s)
}

// 上界为 inf 时只保留有限的下界。两端是镜头报告的范围，不推算中点。
func canonRange(t values) *distanceRange {
	near, far := distance(t["Canon:FocusDistanceLower"]), distance(t["Canon:FocusDistanceUpper"])
	if near != nil && *near == 0 {
		near = nil
	}
	if far != nil && *far == 0 {
		far = nil
	}
	if (near == nil && far == nil) || (near != nil && far != nil && *near > *far) {
		return nil
	}
	return &distanceRange{near, far}
}

func canonList(name string) bool {
	switch name {
	case "Canon:AFAreaWidths", "Canon:AFAreaHeights", "Canon:AFAreaXPositions", "Canon:AFAreaYPositions", canonInFocus:
		return true
	}
	return false
}

func canonVector(s string) string {
	parts := strings.Fields(s)
	if len(parts) == 0 || len(parts) > maxCanonPoints {
		return ""
	}
	for _, part := range parts {
		n, err := strconv.ParseInt(part, 10, 16)
		if err != nil || strconv.FormatInt(n, 10) != part {
			return ""
		}
	}
	return strings.Join(parts, " ")
}

// ExifTool 会把单个合焦点输出为数字，0 是第一个点。多点为逗号分隔的编号。
func canonIndices(s string) string {
	if strings.Contains(s, ",") {
		parts := strings.Split(s, ",")
		if len(parts) > maxCanonPoints {
			return ""
		}
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
			if _, err := strconv.ParseUint(parts[i], 10, 8); err != nil {
				return ""
			}
		}
		s = strings.Join(parts, " ")
	}
	return canonVector(s)
}

// NumAFPoints 是数组长度，ValidAFPoints 是有意义的前缀长度。
// AFPointsSelected 可能包含整个候选点阵，不能当作合焦依据。
func canonFocused(t values) (int, []int) {
	count, err := strconv.Atoi(t["Canon:NumAFPoints"])
	if err != nil || count < 1 || count > maxCanonPoints || focusModes[t["Canon:FocusMode"]] == "mf" {
		return 0, nil
	}
	valid, err := strconv.Atoi(t["Canon:ValidAFPoints"])
	if err != nil || valid < 1 || valid > count {
		return 0, nil
	}
	var seen [maxCanonPoints]bool
	var ids []int
	for _, raw := range strings.Fields(t[canonInFocus]) {
		i, err := strconv.Atoi(raw)
		if err != nil || i < 0 || i >= valid || seen[i] {
			return 0, nil
		}
		seen[i] = true
		ids = append(ids, i)
	}
	return count, ids
}

func canonAcquired(t values) *sourced[bool] {
	if _, ids := canonFocused(t); len(ids) > 0 {
		return &sourced[bool]{true, canonInFocus}
	}
	return nil
}

func canonRegions(t values) *[]Region {
	count, ids := canonFocused(t)
	if len(ids) == 0 {
		return nil
	}
	width, height := t["Canon:AFImageWidth"], t["Canon:AFImageHeight"]
	w, errW := strconv.ParseUint(width, 10, 16)
	h, errH := strconv.ParseUint(height, 10, 16)
	if errW != nil || errH != nil || w == 0 || h == 0 {
		return nil
	}
	xs, ys := strings.Fields(t["Canon:AFAreaXPositions"]), strings.Fields(t["Canon:AFAreaYPositions"])
	ws, hs := strings.Fields(t["Canon:AFAreaWidths"]), strings.Fields(t["Canon:AFAreaHeights"])
	if len(xs) != count || len(ys) != count || len(ws) != count || len(hs) != count {
		return nil
	}
	// EOS 以未旋转画幅中心为原点，Y 向上。展示时再由查看器处理 EXIF 方向。
	regions := make([]Region, 0, len(ids))
	for _, i := range ids {
		x, _ := strconv.Atoi(xs[i]) // 快照的 canonVector 已逐项校验有符号整数。
		y, _ := strconv.Atoi(ys[i])
		box := rect("af_box", canonInFocus, width, height, []string{
			strconv.Itoa(int(w)/2 + x), strconv.Itoa(int(h)/2 - y), ws[i], hs[i],
		})
		if box == nil {
			continue
		}
		// point_code 仅供没有坐标的 af_point 使用。矩形按合焦点列表顺序编号。
		box.Ordinal = int32(len(regions) + 1)
		regions = append(regions, *box)
	}
	if len(regions) == 0 {
		return nil
	}
	return &regions
}
