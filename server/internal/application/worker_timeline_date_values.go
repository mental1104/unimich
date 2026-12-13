package application

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/adapters/metadata"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"path"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const workerTimelinePrefix = "urn:immich:timeline-date:v1:"
const workerTimelineKey = "fork.timeline-date-freeze"
const workerTimelineManualKey = "fork.timeline-date-provenance"

var workerTimelineOriginal = regexp.MustCompile(`^(EXIF|XMP):.*:DateTimeOriginal$`)
var workerTimelineCapture = regexp.MustCompile(`(?:DateTimeOriginal|CreateDate|CreationDate|CreationTime|DateCreated|DateTimeCreated|DateTimeUTC|GPSDateTime|SonyDateTime2|SourceImageCreateTime)$`)

// workerTimelineText 按原可空字符串字段取值，不把其他 JSON 值隐式升级为有效日期证据。
func workerTimelineText(v any) string { s, _ := v.(string); return s }

// workerTimelineParse 借用已对照 Luxon 的日期解析，保留 EXIF 日期和显式时区，不用文件 mtime 回退。
func workerTimelineParse(value, zone string) (time.Time, bool) {
	parsed, ok := metadata.ParseWorkerMetadataDate(value, zone)
	return parsed.Value, ok
}

// workerTimelineIdentifier 按原 JSON.stringify 字段序列化标记；原已有标记保持字段内容，不占用描述或标题。
func workerTimelineIdentifier(date ports.WorkerTimelineDate) string {
	raw, _ := json.Marshal(date)
	return workerTimelinePrefix + base64.RawURLEncoding.EncodeToString(raw)
}

// workerTimelineSame 只比较原七个 provenance 字段，并区分 null 与缺失，未知扩展字段不影响相等。
func workerTimelineSame(a, b ports.WorkerTimelineDate) bool {
	for _, key := range []string{"instant", "timeZone", "source", "estimated", "originalCaptureTimeRecovered", "precision", "originalDateUnknown"} {
		x, xok := a[key]
		y, yok := b[key]
		if xok != yok || !reflect.DeepEqual(x, y) {
			return false
		}
	}
	return true
}

// workerTimelineEmbedded 严格验证首个 timeline 标记及所有 EXIF/XMP DateTimeOriginal，不将损坏标记当作无标记。
func workerTimelineEmbedded(tags map[string]any) (ports.WorkerTimelineDate, error) {
	raw := tags["XMP:XMP-dc:Identifier"]
	values, ok := raw.([]any)
	if !ok {
		values = []any{raw}
	}
	marker := ""
	for _, value := range values {
		v, ok := value.(string)
		if ok && strings.HasPrefix(v, workerTimelinePrefix) {
			marker = v
			break
		}
	}
	if marker == "" {
		return nil, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(strings.TrimPrefix(marker, workerTimelinePrefix), "="))
	if err != nil {
		return nil, err
	}
	var date ports.WorkerTimelineDate
	if err = json.Unmarshal(decoded, &date); err != nil {
		return nil, err
	}
	validSource := false
	for _, source := range []string{"manual", "filename", "first-ingested", "existing-timeline"} {
		validSource = validSource || date["source"] == source
	}
	_, boolean := date["estimated"].(bool)
	_, valid := workerTimelineParse(workerTimelineText(date["instant"]), "UTC")
	_, zoneErr := config.BackupTimeLocation(workerTimelineText(date["timeZone"]))
	if !validSource || !boolean || date["originalCaptureTimeRecovered"] != false || !valid || zoneErr != nil || workerTimelineText(date["timeZone"]) == "" {
		return nil, errors.New("INVALID_EMBEDDED_TIMELINE_DATE")
	}
	if !workerTimelineCompatibleOriginal(tags, date) {
		return nil, errors.New("EMBEDDED_TIMELINE_DATE_CONFLICT")
	}
	return date, nil
}

func ValidOriginalDate(text string) bool { return domain.ValidOriginalDate(text) }

// workerTimelineHasDate 只采用原允许的真实元数据日期；排除系统日期、派生 Composite 字段及1900年前日期。
func workerTimelineHasDate(tags map[string]any) bool {
	for key, value := range tags {
		if strings.HasPrefix(key, "File:") || strings.HasPrefix(key, "System:") || strings.HasPrefix(key, "ExifTool:") || (strings.HasPrefix(key, "Composite:") && key != "Composite:GPSDateTime") {
			continue
		}
		text, ok := value.(string)
		if !ok || !workerTimelineCapture.MatchString(key) {
			continue
		}
		date, ok := workerTimelineParse(text, "UTC")
		if ok && date.Year() >= 1900 {
			return true
		}
	}
	return false
}

// workerTimelineFilename 复用已验证六种游戏截图规则，返回当地墙钟；选择时最终按原逻辑截断至秒。
func workerTimelineFilename(asset ports.WorkerTimelineAsset) *time.Time {
	if !workerGameScreenshot(asset.OriginalFileName, asset.Make, asset.Model) {
		return nil
	}
	name := path.Base(asset.OriginalFileName)
	for index, pattern := range sidecarScreenshotPatterns {
		m := pattern.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		fields := make([]int, 6)
		for i := range fields {
			fields[i], _ = strconv.Atoi(m[i+1])
		}
		if index == 3 {
			fields[0], fields[2] = fields[2], fields[0]
		}
		date := time.Date(fields[0], time.Month(fields[1]), fields[2], fields[3], fields[4], fields[5], 0, time.UTC)
		return &date
	}
	return nil
}

// workerTimelineChoose 沿原人工/锁/历史/文件名/首次入库优先级选择日期，不复用 EXIF timeZone 猜测拍摄位置。
func workerTimelineChoose(asset ports.WorkerTimelineAsset, historical bool, manual map[string]any, embedded ports.WorkerTimelineDate) (ports.WorkerTimelineDate, error) {
	locked := false
	for _, key := range asset.LockedProperties {
		locked = locked || key == "dateTimeOriginal"
	}
	if embedded != nil && manual == nil && !locked {
		return embedded, nil
	}
	named := workerTimelineFilename(asset)
	// 历史手机导入可能把 UTC 瞬间直接存入本地时间列。手机记录和原拍摄时间吻合时以瞬间为准，不能再减一次时差。
	mobile := asset.MobileCreated != nil && asset.DateTimeOriginal != nil && asset.MobileCreated.Equal(*asset.DateTimeOriginal) && asset.LocalDateTime.Equal(*asset.DateTimeOriginal)
	preserve := mobile || manual != nil || locked || (historical && named == nil)
	zone := ""
	requested := false
	if manual != nil {
		if value, exists := manual["timeZone"]; exists && value != nil {
			zone = workerTimelineText(value)
			requested = true
		}
	}
	if !requested && preserve && asset.TimeZone != nil {
		zone = *asset.TimeZone
	}
	location, err := config.BackupTimeLocation(zone)
	if err != nil || zone == "" {
		zone = "Asia/Shanghai"
		location, _ = time.LoadLocation(zone)
	}
	local := asset.CreatedAt.In(location)
	var namedLocal *time.Time
	if named != nil {
		value := workerTimelineResolveWall(*named, location, time.Now())
		namedLocal = &value
	}
	if manual != nil && asset.DateTimeOriginal != nil {
		local = asset.DateTimeOriginal.In(location)
	} else if mobile {
		local = asset.DateTimeOriginal.In(location)
	} else if preserve {
		wall := asset.LocalDateTime.UTC()
		local = workerTimelineResolveWall(wall, location, wall)
	} else if namedLocal != nil {
		local = *namedLocal
	}
	source := "first-ingested"
	if manual != nil {
		source = "manual"
	} else if named != nil {
		candidate := namedLocal.Truncate(time.Second)
		if candidate.Equal(local.Truncate(time.Second)) {
			source = "filename"
		} else if preserve {
			source = "existing-timeline"
		}
	} else if preserve {
		source = "existing-timeline"
	}
	estimated := source != "filename"
	if manual != nil {
		estimated = manual["estimated"] == true
	}
	result := ports.WorkerTimelineDate{"instant": local.Truncate(time.Second).UTC().Format("2006-01-02T15:04:05.000Z"), "timeZone": zone, "source": source, "estimated": estimated, "originalCaptureTimeRecovered": false}
	if manual != nil {
		precision := manual["datePrecision"]
		if precision == nil {
			precision = "day"
		}
		result["precision"] = workerTimelineString(precision)
		result["originalDateUnknown"] = manual["originalDateUnknown"] == true
	}
	return result, nil
}

// workerTimelineResolveWall 沿Luxon fixOffset处理DST缺口和重叠；guessAt保留fromISO与keepLocalTime的不同初始偏移。
func workerTimelineResolveWall(wall time.Time, location *time.Location, guessAt time.Time) time.Time {
	_, guess := guessAt.In(location).Zone()
	value := wall.Add(-time.Duration(guess) * time.Second).In(location)
	_, second := value.Zone()
	if second == guess {
		return value
	}
	value = value.Add(-time.Duration(second-guess) * time.Second)
	_, third := value.Zone()
	if third == second {
		return value
	}
	return wall.Add(-time.Duration(min(second, third)) * time.Second).In(location)
}

// workerTimelineString 复现人工datePrecision的JS String转换；数组递归join，对象不泄露成Go map格式。
func workerTimelineString(value any) string {
	switch v := value.(type) {
	case nil:
		return "null"
	case string:
		return v
	case bool:
		if v {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		parts := make([]string, len(v))
		for i, x := range v {
			if x != nil {
				parts[i] = workerTimelineString(x)
			}
		}
		return strings.Join(parts, ",")
	default:
		return "[object Object]"
	}
}

// 已有 XMP 拍摄日期与拟补写时间不一致时保留原片，避免将日期冲突写回文件。
func workerTimelineCompatibleOriginal(tags map[string]any, date ports.WorkerTimelineDate) bool {
	instant, valid := workerTimelineParse(workerTimelineText(date["instant"]), "UTC")
	if !valid {
		return false
	}
	for key, value := range tags {
		if !workerTimelineOriginal.MatchString(key) {
			continue
		}
		parsed, ok := workerTimelineParse(workerTimelineText(value), workerTimelineText(date["timeZone"]))
		if !ok || !parsed.Truncate(time.Second).Equal(instant.Truncate(time.Second)) {
			return false
		}
	}
	return true
}
