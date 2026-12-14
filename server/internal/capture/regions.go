package capture

import (
	"strconv"
	"strings"
)

// rect 保留参考画面和原始中心。主体区域还可以只提供中心，或提供中心和直径。
func rect(kind, source string, width, height string, data []string) *Region {
	if len(data) < 2 || len(data) > 4 {
		return nil
	}
	var n [6]int32
	for i, s := range append([]string{width, height}, data...) {
		v, err := strconv.ParseInt(s, 10, 32)
		if err != nil || v < 0 || v > 1_000_000 {
			return nil
		}
		n[i] = int32(v)
	}
	if n[2] >= n[0] || n[3] >= n[1] {
		return nil
	}
	r := Region{Kind: kind, Ordinal: 1, Source: source, ReferenceWidth: &n[0], ReferenceHeight: &n[1], CenterX: &n[2], CenterY: &n[3]}
	switch len(data) {
	case 3:
		if n[4] == 0 || n[4] > min(n[0], n[1]) {
			return nil
		}
		r.Diameter = &n[4]
	case 4:
		if n[4] == 0 || n[5] == 0 || n[4] > n[0] || n[5] > n[1] {
			return nil
		}
		r.Width = &n[4]
		r.Height = &n[5]
	}
	return &r
}

func subjectRegion(t values) *Region {
	w, h := t["ExifIFD:ExifImageWidth"], t["ExifIFD:ExifImageHeight"]
	const area = "ExifIFD:SubjectArea"
	if r := rect("subject", area, w, h, strings.Fields(t[area])); r != nil {
		return r
	}
	// SubjectLocation 只表示主体中心，不能作为合焦框。
	const location = "ExifIFD:SubjectLocation"
	if xy := strings.Fields(t[location]); len(xy) == 2 {
		return rect("subject", location, w, h, xy)
	}
	return nil
}

// 实测框和点号互斥。0301 只有明确采用 81 点布局时才允许按 A1..I9 解读。
// 0402 的 Z5 II 使用 A1..M23。此处只保留编号，不推算坐标或合焦结果。
func nikonRegions(layout string, rows, columns int) extractFunc[[]Region] {
	source := "Nikon:AFInfo2/" + layout
	return func(t values) *[]Region {
		// 0402 在手动对焦时也能记录辅助区域和独立的 FocusResult，保留原有读法。
		if layout == "0301" && focusModes[t["Nikon:FocusMode"]] == "mf" {
			return nil
		}
		switch t["Nikon:AFCoordinatesAvailable"] {
		case "1":
			box := rect("af_box", source, t["Nikon:AFImageWidth"], t["Nikon:AFImageHeight"], []string{
				t["Nikon:AFAreaXPosition"], t["Nikon:AFAreaYPosition"], t["Nikon:AFAreaWidth"], t["Nikon:AFAreaHeight"],
			})
			if box != nil {
				return &[]Region{*box}
			}
		case "0":
			points := t["Nikon:AFPointsUsed"]
			if points == "" || (layout == "0301" && t["Nikon:FocusPointSchema"] != "81-point") {
				return nil
			}
			var regions []Region
			seen := make([]bool, rows*columns)
			for i, code := range strings.Split(points, ",") {
				// 快照已校验每个点号由一位大写字母和一至三位数字组成。
				row := int(code[0] - 'A')
				col, err := strconv.Atoi(code[1:])
				if err != nil || row >= rows || col < 1 || col > columns || code[1] == '0' || seen[row*columns+col-1] {
					return nil
				}
				seen[row*columns+col-1] = true
				regions = append(regions, Region{Kind: "af_point", Ordinal: int32(i + 1), Source: source, PointCode: &code})
			}
			return &regions
		}
		return nil
	}
}
