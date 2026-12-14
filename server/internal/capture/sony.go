package capture

import (
	"strconv"
	"strings"
)

var sonyAreas = labels{
	"animal eye tracking": "animal_eye_tracking", "eye tracking": "eye_tracking",
	"zone": "zone", "wide": "wide",
}

// 拍摄时的跟踪模式优先，缺失时再采用机身设置的区域模式。
func sonyAreaMode(t values) *string {
	for _, key := range []string{"Sony:AFAreaMode", "Sony:AFAreaModeSetting"} {
		if mode, ok := sonyAreas[t[key]]; ok {
			return &mode
		}
	}
	return nil
}

func sonyISOSetting(s string) string {
	if strings.EqualFold(s, "Auto") {
		return "auto"
	}
	if n, err := strconv.ParseUint(s, 10, 32); err == nil && n > 0 && n <= 1_000_000 {
		return s
	}
	return ""
}

// 用设置值区分自动和固定 ISO，不能从实际曝光 ISO 推断。
func sonyAutoISO(t values) *bool {
	if setting := t["Sony:ISOSetting"]; setting != "" {
		return new(setting == "auto")
	}
	return nil
}

func sonyFocusDistance(t values) *float64 {
	if d := distance(t["Composite:FocusDistance2"]); d != nil && *d > 0 {
		return d
	}
	return nil
}

// ExifTool 的短边可能带前导空格。只接受有效的宽高对，排除 n/a 和原始标志位。
func sonyFrameSize(s string) string {
	w, h, ok := strings.Cut(s, "x")
	if !ok {
		return ""
	}
	width, errW := strconv.ParseUint(strings.TrimSpace(w), 10, 16)
	height, errH := strconv.ParseUint(strings.TrimSpace(h), 10, 16)
	if errW != nil || errH != nil || width == 0 || height == 0 {
		return ""
	}
	return strconv.FormatUint(width, 10) + "x" + strconv.FormatUint(height, 10)
}

// FocusLocation 自带参考画幅。ARW 的传感器尺寸可能包含黑边，不参与坐标换算。
// FocusLocation2 是同一区域的备用中心，不能当作第二个对焦点或合焦证据。
func sonyRegions(t values) *[]Region {
	if focusModes[t["Sony:FocusMode"]] == "mf" {
		return nil
	}
	w, h, ok := strings.Cut(t["Sony:FocusFrameSize"], "x")
	if !ok {
		return nil
	}
	for _, key := range []string{"Sony:FocusLocation", "Sony:FocusLocation2"} {
		p := strings.Fields(t[key])
		if len(p) != 4 {
			continue
		}
		if box := rect("af_box", key+"+FocusFrameSize", p[0], p[1], []string{p[2], p[3], w, h}); box != nil {
			return &[]Region{*box}
		}
	}
	return nil
}
