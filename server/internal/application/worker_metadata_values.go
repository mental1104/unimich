package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var workerMetadataIntegerPrefix = regexp.MustCompile(`^[+-]?\d+`)
var workerMetadataFloatPrefix = regexp.MustCompile(`^[+-]?(?:(?:\d+\.?\d*)|(?:\.\d+))(?:[eE][+-]?\d+)?`)
var workerMetadataSavedOffset = regexp.MustCompile(`^UTC([+-])(\d{1,2})(?::(\d{2}))?$`)
var workerMetadataDateKeys = []string{"SubSecDateTimeOriginal", "SubSecCreateDate", "DateTimeOriginal", "CreationDate", "CreateDate", "MediaCreateDate", "DateTimeCreated", "GPSDateTime", "DateTimeUTC", "SonyDateTime2", "SourceImageCreateTime"}
var mobilePhotoName = regexp.MustCompile(`(?i)^IMG_[0-9]{4,8}\.(png|jpe?g|heic)$`)

// 无区本地时间必须能还原到客户端提交的绝对时间。外部备份另允许文件修改时间比截屏晚几秒。
func mobileCaptureDate(asset ports.WorkerMetadataAsset, wall, modified time.Time, location *time.Location, root string) (ports.WorkerMetadataDates, bool) {
	if location == nil || asset.Type != "IMAGE" || asset.IsEdited {
		return ports.WorkerMetadataDates{}, false
	}
	instant := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), wall.Nanosecond(), location)
	if !workerMetadataWallUTC(instant).Equal(wall) || instant.Equal(wall) {
		return ports.WorkerMetadataDates{}, false
	}
	// 重提取时仅复用与当前原片墙钟和配置偏移同时吻合的既有时间对，保留亚秒精度。
	zone := location.String()
	if asset.LocalDateTime.Equal(wall) && asset.FileCreatedAt.Equal(instant) {
		return ports.WorkerMetadataDates{DateTimeOriginal: instant.UTC(), LocalDateTime: wall, TimeZone: &zone}, true
	}
	if asset.BackupChecksum != nil {
		return ports.WorkerMetadataDates{}, false
	}
	for _, file := range asset.Files {
		if file.Type == "sidecar" {
			return ports.WorkerMetadataDates{}, false
		}
	}
	matches := instant.Unix() == asset.FileCreatedAt.Unix()
	if asset.IsExternal {
		if !filepath.IsAbs(root) || filepath.Clean(root) == "/" || !strings.HasPrefix(filepath.Clean(asset.OriginalPath), filepath.Clean(root)+"/") {
			return ports.WorkerMetadataDates{}, false
		}
		name := filepath.Base(asset.OriginalPath)
		if !strings.HasPrefix(name, wall.Format("IMG_20060102_150405")+".") {
			return ports.WorkerMetadataDates{}, false
		}
		delay := modified.Sub(instant)
		matches = matches || (delay >= 0 && delay <= 5*time.Second)
	} else if !mobilePhotoName.MatchString(asset.OriginalFileName) {
		return ports.WorkerMetadataDates{}, false
	}
	if !matches {
		return ports.WorkerMetadataDates{}, false
	}
	return ports.WorkerMetadataDates{DateTimeOriginal: instant.UTC(), LocalDateTime: wall, TimeZone: &zone}, true
}

// workerMetadataWallUTC 返回时间在当前时区的年月日时分秒，以UTC存储墙钟而非转换瞬间。
func workerMetadataWallUTC(value time.Time) time.Time {
	return time.Date(value.Year(), value.Month(), value.Day(), value.Hour(), value.Minute(), value.Second(), value.Nanosecond(), time.UTC)
}

// workerMetadataSavedZone 沿保存EXIF的UTC/固定区/IANA名字读取，不对非法旧时区猜测本地默认。
func workerMetadataSavedZone(zone string) *time.Location {
	if zone == "" {
		return nil
	}
	if zone == "UTC" || zone == "UTC+0" {
		return time.UTC
	}
	if loc, e := time.LoadLocation(zone); e == nil {
		return loc
	}
	if m := workerMetadataSavedOffset.FindStringSubmatch(zone); m != nil {
		h, _ := strconv.Atoi(m[2])
		minutes, _ := strconv.Atoi(m[3])
		if h > 14 || minutes > 59 {
			return nil
		}
		seconds := (h*60 + minutes) * 60
		if m[1] == "-" {
			seconds = -seconds
		}
		return time.FixedZone(zone, seconds)
	}
	return nil
}

// workerMetadataChooseDates 保留原优先标签、截图文件名权威标签保护、显式UTC+0与最早文件时间回退。
func workerMetadataChooseDates(asset ports.WorkerMetadataAsset, tags ports.WorkerMetadataParsedTags, stats ports.WorkerMetadataFileStat, now time.Time, backupLocation *time.Location, backupRoot string) ports.WorkerMetadataDates {
	var selected *ports.WorkerMetadataDate
	for _, key := range workerMetadataDateKeys {
		if date, ok := tags.Dates[key]; ok {
			copy := date
			selected = &copy
			break
		}
	}
	name := asset.OriginalFileName
	if name == "" {
		name = asset.OriginalPath
	}
	camera := func(key string) *string {
		if v, ok := tags.Tags[key].(string); ok {
			return &v
		}
		return nil
	}
	if workerGameScreenshot(name, camera("Make"), camera("Model")) {
		authoritative := false
		for _, key := range []string{"SubSecDateTimeOriginal", "DateTimeOriginal", "GPSDateTime", "DateTimeUTC"} {
			if date, ok := tags.Dates[key]; ok {
				copy := date
				selected = &copy
				authoritative = true
				break
			}
		}
		if !authoritative {
			for index, pattern := range sidecarScreenshotPatterns {
				m := pattern.FindStringSubmatch(filepath.Base(name))
				if m == nil {
					continue
				}
				f := make([]int, 6)
				for i := range f {
					f[i], _ = strconv.Atoi(m[i+1])
				}
				if index == 3 {
					f[0], f[2] = f[2], f[0]
				}
				millis := 0
				if index == 1 && len(m) > 7 {
					hundredth, _ := strconv.Atoi(m[7])
					millis = hundredth * 10
				}
				if index == 4 && len(m) > 7 {
					millis, _ = strconv.Atoi(m[7])
				}
				wall := time.Date(f[0], time.Month(f[1]), f[2], f[3], f[4], f[5], millis*1000000, time.UTC)
				date := ports.WorkerMetadataDate{Value: wall}
				if tags.ZoneLocation != nil {
					date.Value = versionISOLocal(wall, now, tags.ZoneLocation)
					date.HasZone = true
					date.Zone = tags.Zone
				}
				selected = &date
				break
			}
		}
	}
	var zone *string
	if tags.Zone != "" {
		copy := tags.Zone
		zone = &copy
	} else if selected != nil && (strings.HasSuffix(selected.Raw, "Z") || strings.HasSuffix(selected.Raw, "+00:00")) {
		zero := "UTC+0"
		zone = &zero
	}
	if selected != nil {
		instant := selected.Value
		if !selected.HasZone {
			instant = workerMetadataWallUTC(instant)
			if zone == nil && tags.ZoneLocation == nil && selected.Zone == "" {
				if dates, ok := mobileCaptureDate(asset, instant, stats.ModifiedAt, backupLocation, backupRoot); ok {
					return dates
				}
			}
		}
		loc := time.UTC
		if tags.ZoneLocation != nil {
			loc = tags.ZoneLocation
		}
		local := instant.In(loc)
		return ports.WorkerMetadataDates{DateTimeOriginal: instant, LocalDateTime: workerMetadataWallUTC(local), TimeZone: zone}
	}
	earliest := asset.FileCreatedAt
	if stats.ModifiedAt.Before(earliest) {
		earliest = stats.ModifiedAt
	}
	if !stats.BirthTime.IsZero() && !stats.BirthTime.Equal(time.Unix(0, 0)) && stats.BirthTime.Before(earliest) {
		earliest = stats.BirthTime
	}
	return ports.WorkerMetadataDates{DateTimeOriginal: workerMetadataMilliseconds(earliest), LocalDateTime: workerMetadataMilliseconds(earliest), TimeZone: zone}
}

// workerMetadataValidate 沿原数组首项/字符串拒绝/有限PG int范围规则，不提前四舍五入尺寸或曝光参数。
func workerMetadataValidate(value any) any {
	if values, ok := value.([]any); ok {
		if len(values) == 0 {
			return nil
		}
		value = values[0]
	}
	switch number := value.(type) {
	case string:
		return nil
	case float64:
		if math.IsNaN(number) || math.IsInf(number, 0) || number < -2147483648 || number > 2147483647 {
			return nil
		}
	}
	return value
}

// workerMetadataNumberPointer 将已验证数值转换为可空浮点，仅用于原数值型资产列。
func workerMetadataNumberPointer(value any) *float64 {
	number, ok := workerMetadataValidate(value).(float64)
	if !ok {
		return nil
	}
	return &number
}

// workerMetadataParseInt 复现原Number.parseInt前缀读取，包含合法0x前缀；无数值返回NaN。
func workerMetadataParseInt(value any) float64 {
	text := workerMetadataTrim(versionISOText(value))
	sign := 1.0
	if strings.HasPrefix(text, "-") {
		sign = -1
		text = text[1:]
	} else {
		text = strings.TrimPrefix(text, "+")
	}
	if strings.HasPrefix(strings.ToLower(text), "0x") {
		digits := ""
		for _, r := range text[2:] {
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				break
			}
			digits += string(r)
		}
		n, e := strconv.ParseUint(digits, 16, 64)
		if e == nil {
			return sign * float64(n)
		}
		return math.NaN()
	}
	match := workerMetadataIntegerPrefix.FindString(text)
	number, e := strconv.ParseFloat(match, 64)
	if e != nil {
		return math.NaN()
	}
	return sign * number
}

// workerMetadataParseFloat 复现原Number.parseFloat持续时间解析，不把后缀文本当作全串失败。
func workerMetadataParseFloat(value any) float64 {
	match := workerMetadataFloatPrefix.FindString(workerMetadataTrim(versionISOText(value)))
	number, e := strconv.ParseFloat(match, 64)
	if e != nil {
		return math.NaN()
	}
	return number
}

// workerMetadataJSNumber 对GPS和fps保留Number的缺失/空/布尔/数组转换，避免将空标签当NaN或反之。
func workerMetadataJSNumber(value any, exists bool) float64 {
	if !exists {
		return math.NaN()
	}
	raw, e := json.Marshal(value)
	if e != nil {
		return math.NaN()
	}
	return metadataFaceNumber(raw)

}

// workerMetadataFirstNullish 返回首个非nil标签，保留false、0和空字符串的原??语义。
func workerMetadataFirstNullish(values ...any) any {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

// workerMetadataFirstTruthy 返回原||选择的值，不误丢弃空数组/对象。
func workerMetadataFirstTruthy(values ...any) any {
	for _, v := range values {
		if workerPayloadTruthy(v) {
			return v
		}
	}
	if len(values) > 0 {
		return values[len(values)-1]
	}
	return nil

}

// workerMetadataTagStrings 保留三种原标签来源的优先级和层级转义；非法已存在结构向上传播，不静默清空旧标签。
func workerMetadataTagStrings(tags map[string]any) ([]string, error) {
	toString := func(v any) string {
		if v == nil {
			return "undefined"
		}
		return versionISOText(v)
	}
	if value := tags["TagsList"]; workerPayloadTruthy(value) {
		values, ok := value.([]any)
		if !ok {
			return nil, errors.New("invalid TagsList structure")
		}
		out := make([]string, len(values))
		for i, v := range values {
			out[i] = toString(v)
		}
		return out, nil
	}
	if value := tags["HierarchicalSubject"]; workerPayloadTruthy(value) {
		values, ok := value.([]any)
		if !ok {
			return nil, errors.New("invalid HierarchicalSubject structure")
		}
		out := make([]string, len(values))
		for i, v := range values {
			if _, number := v.(float64); number {
				out[i] = toString(v)
				continue
			}
			text, ok := v.(string)
			if !ok {
				return nil, errors.New("invalid hierarchical tag")
			}
			parts := strings.Split(text, "|")
			for j := range parts {
				parts[j] = strings.ReplaceAll(parts[j], "/", "|")
			}
			out[i] = strings.Join(parts, "/")
		}
		return out, nil
	}
	if value := tags["Keywords"]; workerPayloadTruthy(value) {
		values, ok := value.([]any)
		if !ok {
			values = []any{value}
		}
		out := make([]string, len(values))
		for i, v := range values {
			out[i] = toString(v)
		}
		return out, nil
	}
	return []string{}, nil
}

// workerMetadataHasFaces 保留原RegionInfo/AppliedToDimensions及非空RegionList门槛，具体区域校验由真实人物分支负责。
func workerMetadataHasFaces(tags map[string]any) bool {
	region, ok := tags["RegionInfo"].(map[string]any)
	if !ok || !workerPayloadTruthy(region["AppliedToDimensions"]) {
		return false
	}
	list, ok := region["RegionList"].([]any)
	return ok && len(list) > 0
}

// prepare 在ctx下构建原EXIF和资产写入；地理开启时复用原数据库逆地理逻辑，标签锁留给实际SQL。
func (s *WorkerMetadata) prepare(ctx context.Context, asset ports.WorkerMetadataAsset, result ports.WorkerMetadataReadResult, stats ports.WorkerMetadataFileStat, dates ports.WorkerMetadataDates, policy ports.WorkerMetadataPolicy) (map[string]any, ports.WorkerMetadataAssetUpdate, error) {
	tags := result.Parsed.Tags
	var width, height any
	if value, ok := tags["ImageSize"]; ok && value != nil {
		parts := strings.Split(versionISOText(value), "x")
		if len(parts) > 0 {
			n := workerMetadataParseInt(parts[0])
			if !math.IsNaN(n) && n != 0 {
				width = n
			}
		}
		if len(parts) > 1 {
			n := workerMetadataParseInt(parts[1])
			if !math.IsNaN(n) && n != 0 {
				height = n
			}
		}
	}
	if !workerPayloadTruthy(width) || !workerPayloadTruthy(height) {
		width, height = tags["ImageWidth"], tags["ImageHeight"]
	}
	latitude, hasLat := tags["GPSLatitude"]
	longitude, hasLon := tags["GPSLongitude"]
	lat, lon := workerMetadataJSNumber(latitude, hasLat), workerMetadataJSNumber(longitude, hasLon)
	var storedLat, storedLon any
	geo := domain.GeodataLocation{}
	if !math.IsNaN(lat) && !math.IsNaN(lon) && (lat != 0 || lon != 0) {
		storedLat, storedLon = lat, lon
		if policy.ReverseGeocoding {
			if s.deps.Geocoder == nil {
				return nil, ports.WorkerMetadataAssetUpdate{}, errors.New("worker metadata geocoder not wired")
			}
			locations, e := s.deps.Geocoder.Reverse(ctx, lat, lon)
			if e != nil {
				return nil, ports.WorkerMetadataAssetUpdate{}, e
			}
			if len(locations) > 0 {
				geo = locations[0]
			}
		}
	}
	list, e := workerMetadataTagStrings(tags)
	if e != nil {
		return nil, ports.WorkerMetadataAssetUpdate{}, e
	}
	var storedTags any
	if len(list) > 0 {
		storedTags = list
	}
	orientation := workerMetadataValidate(tags["Orientation"])
	var orientationText any
	if orientation != nil {
		orientationText = versionISOText(orientation)
	}
	var projection any
	if workerPayloadTruthy(tags["ProjectionType"]) {
		value, ok := tags["ProjectionType"].(string)
		if !ok {
			return nil, ports.WorkerMetadataAssetUpdate{}, errors.New("invalid ProjectionType")
		}
		projection = cases.Upper(language.Und).String(value)
	}
	var bits any
	for _, key := range []string{"BitsPerSample", "ComponentBitDepth", "ImagePixelDepth", "BitDepth", "ColorBitDepth"} {
		value := tags[key]
		if _, ok := value.(string); ok {
			value = workerMetadataParseInt(value)
		}
		if n, ok := value.(float64); ok && !math.IsNaN(n) {
			if n != 0 && n >= 24 && math.Mod(n, 3) == 0 {
				n /= 3
			}
			bits = n
			break
		}
	}
	var colorspace any
	if value, ok := tags["ColorSpace"]; ok {
		colorspace = versionISOText(value)
	}
	device, _ := tags["Device"].(map[string]any)
	samsung := any(nil)
	if workerPayloadTruthy(tags["SamsungModel"]) {
		samsung = "Samsung"
	}
	makeName := workerMetadataFirstNullish(tags["Make"], device["Manufacturer"], tags["AndroidMake"], tags["DeviceManufacturer"], samsung)
	model := workerMetadataFirstNullish(tags["Model"], device["ModelName"], tags["AndroidModel"], tags["DeviceModelName"], tags["Author"])
	rate, hasRate := tags["VideoFrameRate"]
	fps := workerMetadataValidate(workerMetadataJSNumber(rate, hasRate))
	if result.Video != nil && result.Video.FrameRate != nil {
		fps = *result.Video.FrameRate
	}
	lens := workerMetadataTrim(versionISOText(workerMetadataFirstNullish(tags["LensID"], tags["LensType"], tags["LensSpec"], tags["LensModel"], "")))
	var lensValue any
	if lens != "" && lens != "----" && !strings.HasPrefix(lens, "Unknown") {
		lensValue = lens
	}
	var rating any
	if n, ok := tags["Rating"].(float64); ok && n == -1 {
		rating = n
	} else if n, ok := workerMetadataValidate(tags["Rating"]).(float64); ok && n >= 1 && n <= 5 {
		rating = math.Floor(n + 0.5)
	}
	exif := map[string]any{"assetId": asset.ID, "dateTimeOriginal": dates.DateTimeOriginal, "modifyDate": stats.ModifiedAt, "timeZone": dates.TimeZone, "latitude": storedLat, "longitude": storedLon, "country": geo.Country, "state": geo.State, "city": geo.City, "fileSizeInByte": stats.Size, "exifImageHeight": workerMetadataValidate(height), "exifImageWidth": workerMetadataValidate(width), "orientation": orientationText, "projectionType": projection, "bitsPerSample": bits, "colorspace": colorspace, "make": makeName, "model": model, "fps": fps, "iso": workerMetadataValidate(workerMetadataFirstTruthy(tags["RecommendedExposureIndex"], tags["StandardOutputSensitivity"], tags["ISO"])), "exposureTime": tags["ExposureTime"], "lensModel": lensValue, "fNumber": workerMetadataValidate(tags["FNumber"]), "focalLength": workerMetadataValidate(tags["FocalLength"]), "description": workerMetadataTrim(versionISOText(workerMetadataFirstTruthy(tags["ImageDescription"], tags["Description"], ""))), "profileDescription": workerMetadataFirstTruthy(tags["ProfileDescription"], nil), "rating": rating, "livePhotoCID": workerMetadataFirstNullish(workerMetadataFirstTruthy(tags["ContentIdentifier"], tags["MediaGroupUUID"])), "autoStackId": workerMetadataFirstNullish(tags["BurstID"], tags["BurstUUID"], tags["CameraBurstID"], tags["MediaUniqueID"]), "tags": storedTags}
	seconds := workerMetadataParseFloat(tags["Duration"])
	var duration *float64
	if !math.IsNaN(seconds) && !math.IsInf(seconds, 0) {
		millis := math.Floor(seconds*1000 + 0.5)
		duration = &millis
	}
	o, _ := tags["Orientation"].(float64)
	if o == 5 || o == 6 || o == 7 || o == 8 {
		width, height = height, width
	}
	update := ports.WorkerMetadataAssetUpdate{ID: asset.ID, Dates: dates, ModifiedAt: stats.ModifiedAt, Duration: duration, Width: workerMetadataNumberPointer(width), Height: workerMetadataNumberPointer(height), SetWidth: !asset.IsEdited || asset.Width == nil, SetHeight: !asset.IsEdited || asset.Height == nil}
	return exif, update, nil
}

// workerMetadataStreams 将已实际探测的主流和包映射原可选CTE，不因缺少新流而删除旧持久化流。
func workerMetadataStreams(id string, result ports.WorkerMetadataReadResult) (json.RawMessage, json.RawMessage, json.RawMessage, error) {
	var audio, video, keyframes json.RawMessage
	var e error
	if result.Format != nil && result.Audio != nil && result.Audio.CodecName != nil && *result.Audio.CodecName != "" {
		v := result.Audio
		audio, e = json.Marshal(map[string]any{"assetId": id, "bitrate": v.Bitrate, "index": v.Index, "profile": v.Profile, "codecName": v.CodecName})
		if e != nil {
			return nil, nil, nil, e
		}
	}
	if result.Format != nil && result.Format.FormatName != nil && *result.Format.FormatName != "" && result.Format.FormatLongName != nil && *result.Format.FormatLongName != "" && result.Video != nil && result.Video.CodecName != nil && *result.Video.CodecName != "" && result.Video.TimeBase != nil && *result.Video.TimeBase != 0 {
		v := result.Video
		video, e = json.Marshal(map[string]any{"assetId": id, "bitrate": v.Bitrate, "frameCount": v.FrameCount, "timeBase": v.TimeBase, "index": v.Index, "profile": v.Profile, "level": v.Level, "colorPrimaries": v.ColorPrimaries, "colorTransfer": v.ColorTransfer, "colorMatrix": v.ColorMatrix, "dvProfile": v.DvProfile, "dvLevel": v.DvLevel, "dvBlSignalCompatibilityId": v.DvBlSignalCompatibilityID, "codecName": v.CodecName, "formatName": result.Format.FormatName, "formatLongName": result.Format.FormatLongName, "pixelFormat": v.PixelFormat})
		if e != nil {
			return nil, nil, nil, e
		}
	}
	if p := result.Packets; p != nil && len(p.KeyframePts) > 0 {
		keyframes, e = json.Marshal(map[string]any{"assetId": id, "totalDuration": p.TotalDuration, "packetCount": p.PacketCount, "outputFrames": p.OutputFrames, "pts": p.KeyframePts, "accDuration": p.KeyframeAccDuration, "ownDuration": p.KeyframeOwnDuration})
		if e != nil {
			return nil, nil, nil, e
		}
	}
	return audio, video, keyframes, nil
}

// workerMetadataTrim 对描述/镜头/数值前缀使用原JS空白集合，保留NEL而清除BOM。
func workerMetadataTrim(value string) string {
	return strings.Trim(value, " \t\n\v\f\r\u00a0\ufeff\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000")
}

// workerMetadataMilliseconds 按JS Date TimeClip截为毫秒；负epoch不足一毫秒向零而非向负无穷取整。
func workerMetadataMilliseconds(value time.Time) time.Time {
	millis := value.Unix()*1000 + int64(value.Nanosecond())/1000000
	if value.Unix() < 0 && value.Nanosecond()%1000000 != 0 {
		millis++
	}
	return time.UnixMilli(millis)
}
