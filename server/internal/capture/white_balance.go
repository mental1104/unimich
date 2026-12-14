package capture

import (
	"strconv"
	"strings"

	"github.com/mental1104/immich/server/internal/whitebalance"
)

type balance struct {
	*whitebalance.Info
	source    string
	namedAxes string
}

func readBalance(t values) *balance {
	tags := make(map[string]any, len(t))
	for k, v := range t {
		tags[k] = v
	}
	wb := whitebalance.Parse(tags)
	if wb == nil {
		return nil
	}
	// 模式可来自通用 EXIF，双轴布局由实际微调标签决定。
	namedAxes := "canon_ab_gm"
	if t["Sony:WBShiftAB_GM_Precise"] != "" || t["Sony:WBShiftAB_GM"] != "" {
		namedAxes = "sony_ab_gm"
	}
	// 以首个有证据的模式为主来源。仅有色温或微调时也记录其来源。
	for _, k := range []string{"Nikon:WhiteBalance", "Canon:WhiteBalance", "Sony:WhiteBalance", "ExifIFD:WhiteBalance", "IFD0:WhiteBalance",
		"Canon:ColorTempAsShot", "Apple:ColorTemperature", "XMP-drone-dji:WhiteBalanceCCT", "Nikon:WhiteBalanceFineTune",
		"Canon:WBShiftAB", "Canon:WBShiftGM", "Sony:WBShiftAB_GM_Precise", "Sony:WBShiftAB_GM"} {
		if t[k] == "" {
			continue
		}
		// 精细值可能缺轴或越界，此时解析器实际采用普通双轴值。
		if k == "Sony:WBShiftAB_GM_Precise" && whitebalance.Parse(map[string]any{k: t[k]}) == nil {
			continue
		}
		return &balance{Info: wb, source: k, namedAxes: namedAxes}
	}
	return nil
}

// 聚合模式使用稳定代码，厂商细分保留旧接口中受白名单限制的显示值。
func balanceMode(s string) string {
	switch {
	case strings.HasPrefix(s, "Auto") || strings.HasSuffix(s, " Auto"):
		return "auto"
	case strings.HasPrefix(s, "Manual"):
		return "manual"
	case strings.HasPrefix(s, "Custom"), strings.HasPrefix(s, "PC Set"):
		return "custom"
	case s == "Black & White":
		return "black_white"
	default:
		return strings.ToLower(strings.ReplaceAll(s, " ", "_"))
	}
}

func (wb balance) apply(r *Result) {
	r.WBSource = &wb.source
	if wb.Mode != "" {
		r.WBMode = new(balanceMode(wb.Mode))
		r.WBVariant = &wb.Mode
	}
	if wb.Temperature != 0 {
		r.TemperatureK = new(int16(wb.Temperature))
	}
	if wb.FineTune == "" {
		return
	}
	r.WBFineTuneRaw = &wb.FineTune
	// 解析器已限定符号、精度、取值范围及轴顺序。单独的 G-M 必须留在第二轴。
	parts := strings.Split(wb.FineTune, " / ")
	layout := "nikon_single"
	if len(parts) == 2 {
		layout = "nikon_pair"
	}
	for i, part := range parts {
		if v, ok := strings.CutPrefix(part, "G-M "); ok {
			layout = wb.namedAxes
			i = 1
			part = v
		} else if v, ok := strings.CutPrefix(part, "A-B "); ok {
			layout = wb.namedAxes
			i = 0
			part = v
		}
		if x, err := strconv.ParseFloat(part, 64); err == nil {
			switch i {
			case 0:
				r.WBShift1 = &x
			case 1:
				r.WBShift2 = &x
			}
		}
	}
	r.WBShiftLayout = &layout
}
