package metadata

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
)

var workerMetadataIanaPattern = regexp.MustCompile(`^\w{2,15}(?:/\w{3,15}){0,2}$`)
var workerMetadataNumericPrefix = regexp.MustCompile(`^[+-]?(?:(?:\d+\.?\d*)|(?:\.\d+))(?:[eE][+-]?\d+)?`)
var workerMetadataDatePattern = regexp.MustCompile(`^(\d{4})[:-](\d{1,2})[:-](\d{1,2})[ T](\d{1,2}):(\d{2})(?::(\d{2})(?:\.(\d+))?)?\s*(.*)$`)
var workerMetadataOffsetPattern = regexp.MustCompile(`^(?:(?:UTC|GMT))?([+−-])(\d{1,2})(?::?(\d{2}))?(?::(\d{2}))?$`)
var workerMetadataDateOffsetPattern = regexp.MustCompile(`(?:[+−-]\d{1,2}(?::?\d{2})?(?::\d{2})?|Z|UTC|GMT)$`)
var workerMetadataTzaPattern = regexp.MustCompile(`\s([a-zA-Z]{2,5})$`)
var workerMetadataTzaOffsets = map[string]float64{"UTC": 0, "GMT": 0, "NST": -210, "NDT": -150, "ADT": -180, "EST": -300, "EDT": -240, "CDT": -300, "MST": -420, "MDT": -360, "PST": -480, "PDT": -420, "AKST": -540, "AKDT": -480, "HST": -600, "WET": 0, "WEST": 60, "CET": 60, "CEST": 120, "EET": 120, "EEST": 180, "MSK": 180, "TRT": 180, "WAT": 60, "CAT": 120, "SAST": 120, "EAT": 180, "IRST": 210, "IRDT": 270, "AFT": 270, "PKT": 300, "NPT": 345, "MMT": 390, "ICT": 420, "SGT": 480, "HKT": 480, "PHT": 480, "JST": 540, "KST": 540, "AWST": 480, "ACST": 570, "ACDT": 630, "AEST": 600, "AEDT": 660, "NZST": 720, "NZDT": 780, "CHAST": 765, "CHADT": 825, "COT": -300, "PET": -300, "VET": -240, "BOT": -240, "CLT": -240, "CLST": -180, "ART": -180, "BRT": -180, "UYT": -180, "CVT": -60, "AZOT": -60, "MUT": 240, "SCT": 240}
var workerMetadataNikonPattern = regexp.MustCompile(`(?i)\bnikon\b`)
var workerMetadataValidOffsets = []float64{-660, -600, -570, -540, -510, -480, -420, -360, -300, -240, -210, -180, -150, -120, -60, 0, 60, 120, 180, 210, 240, 270, 300, 330, 345, 360, 390, 420, 480, 510, 525, 540, 570, 585, 600, 630, 660, 720, 765, 780, 825, 840}
var workerMetadataCapturedTags = []string{"SubSecDateTimeOriginal", "SubSecCreateDate", "DateTimeOriginal", "CreateDate", "MediaCreateDate", "CreationDate", "DateTimeCreated", "TimeCreated"}

// workerMetadataOffsetZone 为分钟偏移创建Luxon同名的固定区；限制±14小时并保留历史秒偏移精度。
func workerMetadataOffsetZone(minutes float64) (string, *time.Location) {
	valid := false
	for _, offset := range workerMetadataValidOffsets {
		if minutes == offset {
			valid = true
			break
		}
	}
	if !valid {
		return "", nil
	}
	if minutes == 0 {
		return "UTC", time.UTC
	}
	sign := "+"
	if minutes < 0 {
		sign = "-"
	}
	v := math.Abs(minutes)
	hours := int(v / 60)
	rest := v - float64(hours*60)
	name := fmt.Sprintf("UTC%s%d", sign, hours)
	if rest != 0 {
		name += fmt.Sprintf(":%02d", int(rest))
		if math.Mod(rest, 1) != 0 {
			name += fmt.Sprintf(":%02d", int(math.Round(math.Mod(rest, 1)*60)))
		}
	}
	return name, time.FixedZone(name, int(math.Round(minutes*60)))
}

// workerMetadataZone 仅接受真实IANA名称或明确偏移；不把未知缩写按宿主时区解释。
func workerMetadataZone(value any) (string, *time.Location) {
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			if item != nil {
				return workerMetadataZone(item)
			}
		}
		return "", nil
	case float64:
		return workerMetadataOffsetZone(v * 60)
	case string:
		s := workerMetadataTrim(v)
		if m := workerMetadataTzaPattern.FindStringSubmatchIndex(s); m != nil {
			abbreviation := strings.ToUpper(s[m[2]:m[3]])
			if abbreviation != "UTC" && abbreviation != "GMT" {
				stripped := workerMetadataTrim(s[:m[0]])
				if zone, loc := workerMetadataZone(stripped); loc != nil {
					return zone, loc
				}
				if offset, ok := workerMetadataTzaOffsets[abbreviation]; ok {
					return workerMetadataOffsetZone(offset)
				}
			}
		}
		if s == "Z" || strings.EqualFold(s, "UTC") || strings.EqualFold(s, "GMT") || strings.EqualFold(s, "Zulu") {
			return "UTC", time.UTC
		}
		if m := workerMetadataOffsetPattern.FindStringSubmatch(s); m != nil {
			hours, _ := strconv.Atoi(m[2])
			minutes, _ := strconv.Atoi(m[3])
			seconds, _ := strconv.Atoi(m[4])
			if minutes >= 60 || seconds >= 60 {
				return "", nil
			}
			offset := float64(hours*60+minutes) + float64(seconds)/60
			if m[1] != "+" {
				offset = -offset
			}
			return workerMetadataOffsetZone(offset)
		}
		if workerMetadataIanaPattern.MatchString(s) {
			if loc, e := time.LoadLocation(s); e == nil {
				return s, loc
			}
		}
		if suffix := workerMetadataDateOffsetPattern.FindString(s); suffix != "" && suffix != s {
			return workerMetadataZone(suffix)
		}
	}
	return "", nil
}

// ParseWorkerMetadataDate 解析完整EXIF/ISO拍摄日期；defaultZone只填补未给时区的日期，不覆盖显式偏移。
// 无区日期使用UTC墙钟载体并HasZone=false；日期无效时返回false，不让time.Date自动归一月日。
func ParseWorkerMetadataDate(raw, defaultZone string) (ports.WorkerMetadataDate, bool) {
	m := workerMetadataDatePattern.FindStringSubmatch(workerMetadataTrim(raw))
	if m == nil {
		return workerMetadataLooseDate(raw, defaultZone)
	}
	fields := make([]int, 6)
	for i := range fields {
		fields[i], _ = strconv.Atoi(m[i+1])
	}
	if fields[0] <= 1 || fields[1] < 1 || fields[1] > 12 || fields[2] < 1 || fields[2] > 31 || fields[3] > 23 || fields[4] > 59 || fields[5] > 59 {
		return ports.WorkerMetadataDate{}, false
	}
	fraction := m[7]
	if len(fraction) > 3 {
		fraction = fraction[:3]
	}
	fraction += strings.Repeat("0", 3-len(fraction))
	millis, _ := strconv.Atoi(fraction)
	wall := time.Date(fields[0], time.Month(fields[1]), fields[2], fields[3], fields[4], fields[5], millis*1000000, time.UTC)
	if wall.Day() != fields[2] {
		return ports.WorkerMetadataDate{}, false
	}
	zone, loc := workerMetadataZone(raw)
	explicit := loc != nil
	if !explicit && workerMetadataTrim(m[8]) != "" {
		return ports.WorkerMetadataDate{}, false
	}
	if loc == nil {
		zone, loc = workerMetadataZone(defaultZone)
	}
	hasZone := loc != nil
	if loc == nil {
		loc = time.UTC
	}
	value := workerMetadataResolveWall(wall, loc)
	return ports.WorkerMetadataDate{Raw: raw, Value: value, Zone: zone, HasZone: hasZone, InferredZone: hasZone && !explicit}, true
}

// workerMetadataTagString 沿原String转换读取相机/时区字段；JSON数字不擅自截断。
func workerMetadataTagString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// workerMetadataTagNumber 只解析实际数值或数字字符串，保留NaN作为无效坐标信号。
func workerMetadataTagNumber(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case string:
		f, e := strconv.ParseFloat(workerMetadataNumericPrefix.FindString(workerMetadataTrim(n)), 64)
		if e == nil {
			return f
		}
	}
	return math.NaN()
}

// workerMetadataLikelyOffset 按原误差启发从原有效偏移表选最近项；偏差超过30分钟则不推测。
func workerMetadataLikelyOffset(minutes float64) (string, *time.Location) {
	best, diff := 0.0, math.Inf(1)
	for _, offset := range workerMetadataValidOffsets {
		candidate := math.Abs(minutes - offset)
		if candidate < diff {
			best, diff = offset, candidate
		}
	}
	if diff > 30 {
		return "", nil
	}
	return workerMetadataOffsetZone(best)
}

// NormalizeWorkerMetadataTags 将raw中业务使用的GPS与拍摄日期归一化；geo可为nil，此时保留ExifTool GeolocationTimeZone。
// 其余标签原JSON类型保留，错误/警告不被丢弃；完整日期只进入Dates，不能把任意文本自动当拍摄时间。
func NormalizeWorkerMetadataTags(raw ports.WorkerMetadataRawExif, geo *WorkerMetadataGeoTZ) (ports.WorkerMetadataParsedTags, error) {
	out := ports.WorkerMetadataParsedTags{Tags: map[string]any{}, Dates: map[string]ports.WorkerMetadataDate{}, Errors: []string{}, Warnings: []string{}}
	invalidBytes := map[string]any{}
	for key, encoded := range raw.Tags {
		var value any
		if e := json.Unmarshal(encoded, &value); e != nil {
			return out, e
		}
		fixed, bytes, keep := workerMetadataTagValue(value)
		if keep {
			out.Tags[key] = fixed
			if bytes != nil {
				invalidBytes[key] = bytes
			}
		}
	}
	if value, ok := out.Tags["ExifToolVersion"].(float64); ok {
		out.Tags["ExifToolVersion"] = strconv.FormatFloat(value, 'f', -1, 64)
	}
	for _, key := range []string{"Error", "ExifTool:Error"} {
		if value := workerMetadataTagString(out.Tags[key]); value != "" {
			out.Errors = append(out.Errors, value)
		}
	}
	for _, key := range []string{"Warning", "ExifTool:Warning"} {
		if value := workerMetadataTagString(out.Tags[key]); value != "" {
			out.Warnings = append(out.Warnings, value)
		}
	}
	gpsWarnings, gpsValid := workerMetadataNormalizeGPS(out.Tags)
	out.Warnings = append(out.Warnings, gpsWarnings...)
	lat, lon := workerMetadataTagNumber(out.Tags["GPSLatitude"]), workerMetadataTagNumber(out.Tags["GPSLongitude"])

	for _, key := range []string{"TimeZone", "OffsetTimeOriginal", "OffsetTimeDigitized", "TimeZoneOffset"} {
		zone, loc := workerMetadataZone(out.Tags[key])
		if loc != nil {
			source := key
			if workerMetadataNikonPattern.MatchString(workerMetadataTagString(out.Tags["Make"])) && (strings.EqualFold(workerMetadataTagString(out.Tags["DaylightSavings"]), "yes") || out.Tags["DaylightSavings"] == true) {
				if _, offset := time.Now().In(loc).Zone(); offset != 0 || strings.HasPrefix(zone, "UTC") {
					zone, _ = workerMetadataOffsetZone(float64(offset)/60 + 60)
					source += " (adjusted for DaylightSavings)"
				}
			}
			out.Zone, out.ZoneSource = zone, source
			break
		}
	}
	if out.Zone == "" && gpsValid {
		zone, loc := workerMetadataNormalizeZone(out.Tags["GeolocationTimeZone"])
		if loc != nil {
			out.Zone, out.ZoneSource = zone, "GeolocationTimeZone"
		} else if geo != nil {
			zones, e := geo.FindWorkerMetadataZones(lat, lon)
			if e != nil {
				return out, e
			}
			if len(zones) > 0 {
				if zone, loc := workerMetadataNormalizeZone(zones[0]); loc != nil {
					out.Zone, out.ZoneSource = zone, "GPSLatitude/GPSLongitude"
				}
			}
		}
	}
	if out.Zone == "" {
		for _, key := range workerMetadataCapturedTags {
			zone, loc := workerMetadataZone(out.Tags[key])
			if loc != nil && zone != "UTC" {
				out.Zone, out.ZoneSource = zone, key
				break
			}
		}
	}
	video := strings.HasPrefix(workerMetadataTagString(out.Tags["MIMEType"]), "video/")
	if out.Zone == "" && video {
		out.Zone, out.ZoneSource = "UTC", "defaultVideosToUTC"
	}
	if out.Zone == "" {
		sources := []string{"GPSDateTime", "DateTimeUTC", "GPSDateTimeStamp", "SonyDateTime2"}
		gpsDate := workerMetadataTagString(out.Tags["GPSDateStamp"])
		gpsTime := workerMetadataTagString(out.Tags["GPSTimeStamp"])
		for _, source := range sources {
			value := workerMetadataTagString(out.Tags[source])
			if source == "GPSDateTimeStamp" && gpsDate != "" && gpsTime != "" {
				value = gpsDate + " " + gpsTime
			}
			utc, ok := ParseWorkerMetadataDate(value, "UTC")
			if !ok || utc.Zone != "UTC" {
				continue
			}
			for _, key := range workerMetadataCapturedTags {
				local, ok := ParseWorkerMetadataDate(workerMetadataTagString(out.Tags[key]), "")
				if ok && !local.HasZone {
					zone, loc := workerMetadataLikelyOffset(local.Value.Sub(utc.Value).Minutes())
					if loc != nil {
						out.Zone, out.ZoneSource = zone, "offset between "+key+" and "+source
					}
					break
				}
			}
			break
		}
	}
	if out.Zone == "" {
		stamp, ok := ParseWorkerMetadataDate(workerMetadataTagString(out.Tags["TimeStamp"]), "")
		if ok {
			for _, key := range workerMetadataCapturedTags {
				date, ok := ParseWorkerMetadataDate(workerMetadataTagString(out.Tags[key]), "")
				if !ok {
					continue
				}
				if date.HasZone {
					out.Zone, out.ZoneSource = date.Zone, key
				} else {
					zone, loc := workerMetadataLikelyOffset(math.Floor(date.Value.Sub(stamp.Value).Minutes()))
					if loc != nil {
						out.Zone, out.ZoneSource = zone, "offset between "+key+" and TimeStamp"
					}
				}
				break
			}
		}
	}
	for key, value := range out.Tags {
		rawDate, ok := value.(string)
		if !ok {
			continue
		}
		if !strings.Contains(strings.ToLower(key), "date") && !strings.Contains(strings.ToLower(key), "time") && !strings.Contains(strings.ToLower(key), "creat") {
			continue
		}
		utcTag := strings.Contains(key, "UTC") || strings.HasPrefix(key, "GPS")
		zone := out.Zone
		if utcTag || video {
			zone = "UTC"
		}
		date, ok := ParseWorkerMetadataDate(rawDate, zone)
		if !ok {
			continue
		}
		if video && !utcTag && date.InferredZone && out.Zone != "" {
			_, loc := workerMetadataZone(out.Zone)
			if loc != nil {
				date.Value = date.Value.In(loc)
				date.Zone = out.Zone
			}
		}
		out.Dates[key] = date
	}
	if out.Zone != "" {
		out.Tags["zone"], out.Tags["tz"], out.Tags["zoneSource"], out.Tags["tzSource"] = out.Zone, out.Zone, out.ZoneSource, out.ZoneSource
	}
	for key := range invalidBytes {
		if _, ok := out.Tags[key]; !ok {
			delete(invalidBytes, key)
		}
	}
	if len(invalidBytes) > 0 {
		out.Tags["invalidUtf8Bytes"] = invalidBytes
	}
	if out.Zone != "" {
		_, out.ZoneLocation = workerMetadataZone(out.Zone)
	}
	out.Tags["errors"], out.Tags["warnings"] = out.Errors, out.Warnings
	return out, nil
}

// workerMetadataResolveWall 沿Luxon当前偏移猜测、二次校验和DST空档/重复时刻规则解析墙钟；不依赖Go默认选择。
func workerMetadataResolveWall(wall time.Time, loc *time.Location) time.Time {
	_, guess := time.Now().In(loc).Zone()
	value := wall.Add(-time.Duration(guess) * time.Second).In(loc)
	_, second := value.Zone()
	if second == guess {
		return value
	}
	value = value.Add(-time.Duration(second-guess) * time.Second)
	_, third := value.Zone()
	if third == second {
		return value
	}
	return wall.Add(-time.Duration(min(second, third)) * time.Second).In(loc)
}

// workerMetadataNormalizeZone 对GPS地理结果使用原normalizeZone严格入口，不把非法IANA后缀提取成相反号偏移。
func workerMetadataNormalizeZone(value any) (string, *time.Location) {
	text, ok := value.(string)
	if !ok {
		return "", nil
	}
	text = workerMetadataTrim(text)
	if !workerMetadataIanaPattern.MatchString(text) && !workerMetadataOffsetPattern.MatchString(text) && text != "Z" {
		return "", nil
	}
	return workerMetadataZone(text)
}

// workerMetadataLooseDate 保留原七种英文/桌面截图日期格式；只处理明确英文月名，不猜测日/月数字顺序。
func workerMetadataLooseDate(raw, defaultZone string) (ports.WorkerMetadataDate, bool) {
	text := workerMetadataTrim(raw)
	zone, loc := workerMetadataZone(text)
	explicit := loc != nil
	if m := workerMetadataTzaPattern.FindStringSubmatchIndex(text); m != nil {
		text = workerMetadataTrim(text[:m[0]])
	}
	if suffix := workerMetadataDateOffsetPattern.FindString(text); suffix != "" {
		text = workerMetadataTrim(strings.TrimSuffix(text, suffix))
	}
	layouts := []string{"Jan 2 2006 15:04:05", "Jan 2 2006, 15:04:05", "Mon Jan 2 15:04:05 2006", "Mon 2 Jan 2006 3:04:05 PM", "Mon 2 Jan 2006 15:04:05", "2 Jan 2006 3:04:05 PM", "2 Jan 2006 15:04:05"}
	for _, layout := range layouts {
		wall, e := time.Parse(layout, text)
		if e != nil || wall.Year() <= 1 {
			continue
		}
		if strings.HasPrefix(layout, "Mon ") && len(text) >= 3 && !strings.EqualFold(text[:3], wall.Format("Mon")) {
			continue
		}
		if loc == nil {
			zone, loc = workerMetadataZone(defaultZone)
		}
		hasZone := loc != nil
		if loc == nil {
			loc = time.UTC
		}
		return ports.WorkerMetadataDate{Raw: raw, Value: workerMetadataResolveWall(wall, loc), Zone: zone, HasZone: hasZone, InferredZone: hasZone && !explicit}, true
	}
	return ports.WorkerMetadataDate{}, false
}
