// Package whitebalance 从原片的 ExifTool 标签提取拍摄白平衡，不读取旁车或推算色温。
package whitebalance

import (
	"encoding/json"
	"strconv"
	"strings"
)

type Info struct {
	Mode        string `json:"mode,omitempty"`
	Temperature int    `json:"temperature,omitempty"`
	FineTune    string `json:"fineTune,omitempty"`
}

// Parse 接受 ExifTool 人类可读值，兼容 -G1:4 和 worker 的无组名输出。
func Parse(tags map[string]any) *Info {
	t := selectFields(tags)
	var info Info
	for _, key := range []string{"Nikon:WhiteBalance", "Canon:WhiteBalance", "Sony:WhiteBalance", "ExifIFD:WhiteBalance", "IFD0:WhiteBalance", "WhiteBalance"} {
		info.Mode, info.Temperature = mode(t[key])
		if info.Mode != "" {
			break
		}
	}

	if t.isSony() {
		// Sony 的 ColorTemperature 只在手动 K 档代表本次设定，自动模式不推算。
		if info.Mode == "Manual Temperature (Kelvin)" {
			info.Temperature = t.kelvin("Sony:ColorTemperature", "ColorTemperature")
		}
		info.FineTune = sonyFineTune(t)
	} else {
		// Canon 会在自动或预设模式下也记录手动 K 档的设置。Nikon 的自动测量值
		// 同样不能覆盖手动 K 档，或用来给日光、阴天等预设补一个色温。
		if info.Mode == "Manual Temperature (Kelvin)" {
			info.Temperature = t.kelvin("Canon:ColorTemperature", "ColorTemperature")
		}
		if info.Temperature == 0 {
			info.Temperature = t.kelvin("Canon:ColorTempAsShot", "Apple:ColorTemperature", "XMP-drone-dji:WhiteBalanceCCT", "ColorTempAsShot", "WhiteBalanceCCT")
		}
		if info.Temperature == 0 && strings.EqualFold(t["Make"], "Apple") {
			info.Temperature = t.kelvin("ColorTemperature")
		}
		if info.Temperature == 0 && (strings.HasPrefix(info.Mode, "Auto") || strings.HasSuffix(info.Mode, " Auto")) {
			info.Temperature = t.kelvin("Nikon:ColorTemperatureAuto", "ColorTemperatureAuto")
		}
		info.FineTune = fineTune(t)
	}
	if info == (Info{}) {
		return nil
	}
	return &info
}

type fields map[string]string

func (t fields) isSony() bool {
	for _, key := range []string{"IFD0:Make", "Make"} {
		if makeName := t[key]; makeName != "" {
			return strings.EqualFold(makeName, "Sony")
		}
	}
	return t["Sony:WhiteBalance"] != "" || t["Sony:ColorTemperature"] != "" || t["Sony:WhiteBalanceFineTune"] != "" ||
		t["Sony:WBShiftAB_GM_Precise"] != "" || t["Sony:WBShiftAB_GM"] != ""
}

// 同名标签优先主值，其次按 Copy 序号选择。保留组名以排除 XMP 调色记录、缩略图等来源。
func selectFields(tags map[string]any) fields {
	t := make(fields)
	copies := make(map[string]int)
	for key, raw := range tags {
		name := key[strings.LastIndexByte(key, ':')+1:]
		switch name {
		case "Make", "WhiteBalance", "ColorTemperature", "ColorTempAsShot", "ColorTemperatureAuto", "WhiteBalanceCCT", "WhiteBalanceFineTune",
			"WBShiftAB", "WBShiftGM", "WBShiftAB_GM_Precise", "WBShiftAB_GM":
		default:
			continue
		}
		var s string
		switch v := raw.(type) {
		case string:
			s = strings.TrimSpace(v)
		case float64:
			s = strconv.FormatFloat(v, 'f', -1, 64)
		case int:
			s = strconv.Itoa(v)
		case json.Number:
			s = v.String()
		}
		if s == "" || len(s) > 48 {
			continue
		}
		if group, rest, ok := strings.Cut(key, ":Copy"); ok {
			num, field, _ := strings.Cut(rest, ":")
			n, err := strconv.Atoi(num)
			if err != nil || n < 1 || num != strconv.Itoa(n) || field != name {
				continue
			}
			key = group + ":" + name
			if t[key] != "" && copies[key] <= n {
				continue
			}
			copies[key] = n
		} else {
			delete(copies, key)
		}
		t[key] = s
	}
	// 优先原片声明的品牌，混入其他机型的同名模式不应覆盖标准 EXIF。
	if t.isSony() {
		delete(t, "Nikon:WhiteBalance")
		delete(t, "Canon:WhiteBalance")
	} else {
		delete(t, "Sony:WhiteBalance")
	}
	return t
}

// 对可自由填写的 MakerNotes 字符串只输出已知模式，避免把注释、文件名等当作模式。
func mode(s string) (string, int) {
	if s == "" {
		return "", 0
	}
	if strings.EqualFold(s, "Color Temperature/Color Filter") || strings.EqualFold(s, "Color Temperature") {
		return "Manual Temperature (Kelvin)", 0
	}
	if strings.HasSuffix(s, "K") || strings.HasSuffix(s, "k") {
		if k := kelvin(s); k != 0 {
			return "Manual", k
		}
	}
	for _, label := range []string{
		"Auto", "Auto0", "Auto1", "Auto2", "Natural Auto", "Natural Light Auto", "Auto (ambience priority)",
		"Manual", "Manual Temperature (Kelvin)", "Sunny", "Daylight", "Direct Sunlight", "Cloudy", "Shade", "Flash",
		"Incandescent", "Tungsten", "Fluorescent", "Daylight Fluorescent", "Underwater", "Black & White",
		"Preset", "Custom", "Custom 1", "Custom 2", "Custom 3", "Custom 4", "PC Set1", "PC Set2", "PC Set3", "PC Set4", "PC Set5",
	} {
		if strings.EqualFold(s, label) {
			return label, 0
		}
	}
	return "", 0
}

func (t fields) kelvin(keys ...string) int {
	for _, key := range keys {
		if k := kelvin(t[key]); k != 0 {
			return k
		}
	}
	return 0
}

func kelvin(s string) int {
	if strings.HasSuffix(s, "K") || strings.HasSuffix(s, "k") {
		s = strings.TrimSpace(s[:len(s)-1])
	}
	k, err := strconv.Atoi(s)
	if err != nil || k < 1000 || k > 25000 || s != strconv.Itoa(k) {
		return 0
	}
	return k
}

// Sony 的单值 WhiteBalanceFineTune 与 Nikon 的轴定义不同，只采用明确的双轴值。
func sonyFineTune(t fields) string {
	for _, key := range []string{"Sony:WBShiftAB_GM_Precise", "WBShiftAB_GM_Precise", "Sony:WBShiftAB_GM", "WBShiftAB_GM"} {
		parts := strings.Fields(t[key])
		if len(parts) != 2 {
			continue
		}
		if ab, gm := shift(parts[0]), shift(parts[1]); ab != "" && gm != "" {
			return "A-B " + ab + " / G-M " + gm
		}
	}
	return ""
}

func fineTune(t fields) string {
	for _, key := range []string{"Nikon:WhiteBalanceFineTune", "WhiteBalanceFineTune"} {
		parts := strings.Fields(t[key])
		switch len(parts) {
		case 1:
			if n := shift(parts[0]); n != "" {
				return n
			}
		case 2:
			if a, b := shift(parts[0]), shift(parts[1]); a != "" && b != "" {
				return a + " / " + b
			}
		}
	}
	var axes []string
	for _, prefix := range []string{"Canon:", ""} {
		if ab := shift(t[prefix+"WBShiftAB"]); ab != "" {
			axes = append(axes, "A-B "+ab)
		}
		if gm := shift(t[prefix+"WBShiftGM"]); gm != "" {
			axes = append(axes, "G-M "+gm)
		}
		if len(axes) > 0 {
			break
		}
	}
	return strings.Join(axes, " / ")
}

func shift(s string) string {
	if len(s) == 0 || len(s) > 6 || strings.Trim(s, "+-.0123456789") != "" {
		return ""
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || n < -12 || n > 12 {
		return ""
	}
	if n == 0 {
		return "0"
	}
	if n > 0 {
		return "+" + strconv.FormatFloat(n, 'f', -1, 64)
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}
