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
	const key = "ExifIFD:SubjectArea"
	return rect("subject", key, t["ExifIFD:ExifImageWidth"], t["ExifIFD:ExifImageHeight"], strings.Fields(t[key]))
}

// 仅用于已校验的 0402 布局。保留点阵编号，不据此推断绝对坐标或合焦结果。
func nikonRegions(t values) *[]Region {
	const source = "Nikon:AFInfo2/0402"
	switch t["Nikon:AFCoordinatesAvailable"] {
	case "1":
		box := rect("af_box", source, t["Nikon:AFImageWidth"], t["Nikon:AFImageHeight"], []string{
			t["Nikon:AFAreaXPosition"], t["Nikon:AFAreaYPosition"], t["Nikon:AFAreaWidth"], t["Nikon:AFAreaHeight"],
		})
		if box != nil {
			return &[]Region{*box}
		}
	case "0":
		if points := t["Nikon:AFPointsUsed"]; points != "" {
			var regions []Region
			// Z5 II 的 299 个点按 A1..M23 编号。仅限制编号范围，不推断像素间距。
			var seen [13][23]bool
			for i, code := range strings.Split(points, ",") {
				row := int(code[0] - 'A')
				col, err := strconv.Atoi(code[1:])
				if err != nil || row >= len(seen) || col < 1 || col > len(seen[0]) || code[1] == '0' || seen[row][col-1] {
					return nil
				}
				seen[row][col-1] = true
				regions = append(regions, Region{Kind: "af_point", Ordinal: int32(i + 1), Source: source, PointCode: &code})
			}
			return &regions
		}
	}
	return nil
}
