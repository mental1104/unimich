package capture

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"regexp"
	"strconv"
	"strings"

	"github.com/mental1104/immich/server/internal/whitebalance"
)

// 快照是短期内部任务数据，头部版本只跟二进制格式走，与业务提取器版本分离。
// 每项按标签编号、两字节长度、大端值编码。尾部校验覆盖头部和所有项目。
const (
	header        = "CAP\x01"
	maxSize       = 4096
	maxPointsSize = 2048
)

var badSnapshot = errors.New("invalid capture snapshot")

type tag struct {
	name  string
	clean func(string) string
}

// 编号为下标加一，只能追加。未知标签、图片路径、设备序列、定位和自定义描述均不入快照。
var whitelist = [...]tag{
	{"Make", knownMake}, {"Model", knownModel},
	{"ExifIFD:WhiteBalance", wbLabel}, {"IFD0:WhiteBalance", wbLabel},
	{"Nikon:WhiteBalance", wbLabel}, {"Canon:WhiteBalance", wbLabel},
	{"Nikon:WhiteBalanceFineTune", numeric}, {"Nikon:ColorTemperatureAuto", kelvin},
	{"Canon:ColorTemperature", kelvin}, {"Canon:ColorTempAsShot", kelvin},
	{"Canon:WBShiftAB", numeric}, {"Canon:WBShiftGM", numeric},
	{"Apple:ColorTemperature", kelvin}, {"XMP-drone-dji:WhiteBalanceCCT", kelvin},
	{"ExifIFD:ExposureCompensation", numeric}, {"ExifIFD:MeteringMode", metering.keep},
	{"ExifIFD:SubjectArea", numeric}, {"ExifIFD:ExifImageWidth", numeric}, {"ExifIFD:ExifImageHeight", numeric},
	{"Nikon:AFInfo2Version", numeric}, {"Nikon:AFCoordinatesAvailable", flag},
	{"Nikon:AFImageWidth", numeric}, {"Nikon:AFImageHeight", numeric},
	{"Nikon:AFAreaXPosition", numeric}, {"Nikon:AFAreaYPosition", numeric},
	{"Nikon:AFAreaWidth", numeric}, {"Nikon:AFAreaHeight", numeric},
	{"Nikon:AFPointsUsed", pointCodes}, {"Nikon:FocusResult", focusResults.keep},
	{"Nikon:FocusMode", focusModes.keep}, {"Nikon:AFAreaMode", afAreas.keep},
	{"Nikon:FocusDistance", distanceText}, {"Nikon:AutoISO", flag}, {"Nikon:ShootingMode", shootingAuto},
	{"Nikon:VibrationReduction", stabilization.keep}, {"Nikon:PictureControlName", pictureProfiles.keep},
	{"Apple:AFStable", flag}, {"Apple:AFConfidence", numeric}, {"Apple:FocusDistanceRange", distanceText},
	{"Canon:ImageStabilization", canonStabilization}, {"Canon:PictureStyle", pictureProfiles.keep},
	{"Canon:FocusMode", canonFocusMode},
	{"Sony:WhiteBalance", wbLabel}, {"Sony:ColorTemperature", kelvin},
	{"Sony:WBShiftAB_GM_Precise", numeric}, {"Sony:WBShiftAB_GM", numeric},
	{"Sony:ISOSetting", sonyISOSetting}, {"Sony:ImageStabilization", stabilization.keep},
	{"Sony:CreativeStyle", pictureProfiles.keep}, {"Sony:FocusMode", focusModes.keep},
	{"Sony:AFAreaMode", sonyAreas.keep}, {"Sony:AFAreaModeSetting", sonyAreas.keep},
	{"Sony:FocusLocation", numeric}, {"Sony:FocusLocation2", numeric},
	{"Sony:FocusFrameSize", sonyFrameSize}, {"Composite:FocusDistance2", distanceText},
	{"Canon:AFAreaMode", canonAreas.keep}, {"Canon:FocusDistanceLower", distanceText}, {"Canon:FocusDistanceUpper", distanceText},
	{"Canon:AFImageWidth", numeric}, {"Canon:AFImageHeight", numeric},
	{"Canon:NumAFPoints", numeric}, {"Canon:ValidAFPoints", numeric},
	{"Canon:AFAreaWidths", canonVector}, {"Canon:AFAreaHeights", canonVector},
	{"Canon:AFAreaXPositions", canonVector}, {"Canon:AFAreaYPositions", canonVector},
	{"Canon:AFPointsInFocus", canonIndices},
	{"Nikon:FocusPointSchema", labels{"81-point": "81-point"}.keep},
	{"ExifIFD:SubjectDistance", distanceText}, {"ExifIFD:SubjectLocation", numeric},
}

var tagIDs = func() map[string]byte {
	m := make(map[string]byte, len(whitelist))
	for i, t := range whitelist {
		m[t.name] = byte(i + 1)
	}
	return m
}()

func numberText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int32:
		return strconv.Itoa(int(x))
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

// ExifTool 的多值数字可为带空格文本或数组。只支持有限的一层数组。
func text(name string, v any) string {
	limit := 4
	if canonList(name) {
		limit = maxCanonPoints
	}
	var parts []string
	switch list := v.(type) {
	case []any:
		if len(list) > limit {
			return ""
		}
		for _, p := range list {
			s := numberText(p)
			if len(s) == 0 || len(s) > 16 {
				return ""
			}
			parts = append(parts, s)
		}
	case []int:
		if len(list) > limit {
			return ""
		}
		for _, p := range list {
			parts = append(parts, strconv.Itoa(p))
		}
	case []float64:
		if len(list) > limit {
			return ""
		}
		for _, p := range list {
			parts = append(parts, numberText(p))
		}
	default:
		return numberText(v)
	}
	return strings.Join(parts, " ")
}

// 仅保留能被正式白平衡解析器识别的模式，过滤自定义字符串。
func wbLabel(s string) string {
	if whitebalance.Parse(map[string]any{"WhiteBalance": s}) == nil {
		return ""
	}
	return s
}

func numeric(s string) string {
	if strings.Trim(s, "0123456789./+- ") != "" {
		return ""
	}
	return s
}
func kelvin(s string) string {
	if strings.HasSuffix(s, "K") || strings.HasSuffix(s, "k") {
		s = strings.TrimSpace(s[:len(s)-1])
	}
	k, err := strconv.Atoi(s)
	if err != nil || k < 1000 || k > 25000 || strconv.Itoa(k) != s {
		return ""
	}
	return s
}
func distanceText(s string) string { return numeric(strings.TrimSpace(strings.TrimSuffix(s, "m"))) }

func flag(s string) string {
	switch strings.ToLower(s) {
	case "yes", "on", "true", "1":
		return "1"
	case "no", "off", "false", "0":
		return "0"
	}
	return ""
}

func shootingAuto(s string) string {
	for _, part := range strings.Split(s, ",") {
		if strings.TrimSpace(part) == "Auto ISO" {
			return "Auto ISO"
		}
	}
	return ""
}

var pointLabel = regexp.MustCompile("^[A-Z][0-9]{1,3}$")

func pointCodes(s string) string {
	if len(s) > maxPointsSize {
		return ""
	}
	parts := strings.Split(s, ",")
	if len(parts) > 299 {
		return ""
	}
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
		if !pointLabel.MatchString(parts[i]) {
			return ""
		}
	}
	return strings.Join(parts, ",")
}

func clean(t tag, s string) string {
	if s == "" || len(s) > maxPointsSize || (len(s) > 96 && t.name != "Nikon:AFPointsUsed" && !canonList(t.name)) || strings.ContainsAny(s, "\r\n\x00") {
		return ""
	}
	return t.clean(strings.TrimSpace(s))
}

// qualified 识别 -G1:4 的厂商标签、Copy 编号和 Worker 的扁平可读值。
// 扁平厂商名冲突只按相机品牌解析，排除 XMP 或缩略图组的同名标签。
func qualified(k, makeName string) (string, int) {
	if len(k) > 100 {
		return "", 0
	}
	priority := 0
	if group, rest, ok := strings.Cut(k, ":Copy"); ok {
		copyID, name, ok := strings.Cut(rest, ":")
		n, err := strconv.Atoi(copyID)
		if !ok || err != nil || n < 1 || n > 999 || strconv.Itoa(n) != copyID {
			return "", 0
		}
		k = group + ":" + name
		priority = n
	}
	switch k {
	case "IFD0:Make", "IFD0:Model":
		return strings.TrimPrefix(k, "IFD0:"), priority
	case "IFD0:ExposureCompensation", "IFD0:MeteringMode", "IFD0:SubjectArea", "IFD0:SubjectLocation",
		"IFD0:SubjectDistance", "IFD0:ExifImageWidth", "IFD0:ExifImageHeight":
		return "ExifIFD:" + strings.TrimPrefix(k, "IFD0:"), 1000 + priority
	}
	if strings.Contains(k, ":") {
		if makeName != "" && makeName != sony.makeName && (strings.HasPrefix(k, "Sony:") || k == "Composite:FocusDistance2") {
			return "", 0
		}
		if makeName == sony.makeName && (strings.HasPrefix(k, "Nikon:") || strings.HasPrefix(k, "Canon:")) {
			return "", 0
		}
		return k, priority
	}
	switch k {
	case "Make", "Model":
		return k, 2000
	case "WhiteBalanceCCT":
		return "XMP-drone-dji:WhiteBalanceCCT", 2000
	case "WhiteBalance":
		if makeName == nikon.makeName || makeName == canon.makeName || makeName == sony.makeName {
			return makeName + ":" + k, 2000
		}
	case "FocusDistance2":
		if makeName == sony.makeName {
			return "Composite:" + k, 2000
		}
	case "WhiteBalanceFineTune", "ColorTemperatureAuto":
		if makeName == sony.makeName {
			return "", 0
		}
		// 兼容缺少 Make 的无组白平衡标签，沿用既有解析器的轴语义。
		return "Nikon:" + k, 2000
	case "ColorTempAsShot", "WBShiftAB", "WBShiftGM":
		return "Canon:" + k, 2000
	case "ColorTemperature":
		// Canon 和 Sony 仅在手动 K 档读取设置值。Apple 读原片实测值。
		if makeName == "" {
			return "Canon:" + k, 2000
		}
	}
	if tagIDs["ExifIFD:"+k] != 0 {
		return "ExifIFD:" + k, 2000
	}
	return makeName + ":" + k, 2000
}

// 去掉 MakerNotes 后的无组输出只剩标准 EXIF Auto/Manual，不能单凭机身名标成厂商白平衡。
func hasMakerBalance(tags map[string]any, makeName string) bool {
	switch makeName {
	case canon.makeName:
		return tags["CanonModelID"] != nil || tags["WBShiftAB"] != nil || tags["WBShiftGM"] != nil
	case nikon.makeName:
		return tags["AFInfo2Version"] != nil || tags["WhiteBalanceFineTune"] != nil || tags["ColorTemperatureAuto"] != nil
	case sony.makeName:
		return tags["SonyModelID"] != nil || tags["WBShiftAB_GM_Precise"] != nil || tags["WBShiftAB_GM"] != nil
	}
	return false
}

// Snapshot 从一次原片读取中筛选短期标签。仅在原片已成功读取后调用。
// 缺少拍摄标签也是有效的读取结果。排序与 Go map 的遍历顺序无关。
func Snapshot(tags map[string]any) ([]byte, error) {
	if tags == nil || tags["Error"] != nil || tags["ExifTool:Error"] != nil {
		return nil, errors.New("capture source not read")
	}
	var vals [len(whitelist) + 1]string
	var ranks [len(whitelist) + 1]int
	put := func(k string, v any, makeName string) {
		name, rank := qualified(k, makeName)
		if k == "WhiteBalance" && (v == "Auto" || v == "Manual") && !hasMakerBalance(tags, makeName) {
			name = "ExifIFD:WhiteBalance"
		}
		id := tagIDs[name]
		if id == 0 || vals[id] != "" && rank >= ranks[id] {
			return
		}
		if s := clean(whitelist[id-1], text(name, v)); s != "" {
			vals[id] = s
			ranks[id] = rank
		}
	}
	for k, v := range tags {
		if k == "Make" || strings.HasSuffix(k, ":Make") {
			put(k, v, "")
		}
	}
	for k, v := range tags {
		put(k, v, vals[tagIDs["Make"]])
	}
	out := make([]byte, 0, 256)
	out = append(out, header...)
	for n := 1; n <= len(whitelist); n++ {
		if s := vals[n]; s != "" {
			out = append(out, byte(n))
			out = binary.BigEndian.AppendUint16(out, uint16(len(s)))
			out = append(out, s...)
		}
	}
	if len(out)+4 > maxSize {
		return nil, errors.New("capture snapshot too large")
	}
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out)), nil
}

func decode(b []byte) (values, error) {
	if len(b) < len(header)+4 || len(b) > maxSize || string(b[:len(header)]) != header {
		return nil, badSnapshot
	}
	body := b[:len(b)-4]
	if crc32.ChecksumIEEE(body) != binary.BigEndian.Uint32(b[len(body):]) {
		return nil, badSnapshot
	}
	t := make(values)
	var last byte
	for data := body[len(header):]; len(data) > 0; {
		if len(data) < 3 || data[0] <= last || int(data[0]) > len(whitelist) {
			return nil, badSnapshot
		}
		last = data[0]
		n := int(binary.BigEndian.Uint16(data[1:3]))
		data = data[3:]
		if n == 0 || n > len(data) {
			return nil, badSnapshot
		}
		field := whitelist[last-1]
		s := string(data[:n])
		if clean(field, s) != s {
			return nil, badSnapshot
		}
		t[field.name] = s
		data = data[n:]
	}
	return t, nil
}

// TagNames 返回历史批量读取所需的 ExifTool 标签名，不含组名前缀和命令行选项。
// 白名单内同名标签只请求一次，仍需保留 ExifTool 的组名以区分来源。
func TagNames() []string {
	names := make([]string, 0, len(whitelist))
	seen := make(map[string]bool)
	for _, tag := range whitelist {
		name := tag.name[strings.LastIndexByte(tag.name, ':')+1:]
		if !seen[name] {
			names = append(names, name)
			seen[name] = true
		}
	}
	return names
}
