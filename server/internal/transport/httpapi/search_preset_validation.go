package httpapi

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

// presetUUIDPattern 来自冻结 Zod uuid() 的原模式；路径参数仍使用独立 UUID v4 规则。
var presetUUIDPattern = regexp.MustCompile(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

// presetNull 判断 raw 是否为显式 JSON null，不将缺失字节视为 null。
func presetNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// presetText 校验 raw 为字符串并按 JS UTF-16 长度检查 min/max；trim 仅用于名称的原 ECMAScript trim。
func presetText(raw json.RawMessage, min, max int, trim bool) (string, error) {
	var text string
	if len(raw) == 0 || presetNull(raw) || json.Unmarshal(raw, &text) != nil {
		return "", invalidBody()
	}
	if trim {
		text = strings.TrimFunc(text, func(r rune) bool { return (unicode.IsSpace(r) && r != '\u0085') || r == '\ufeff' })
	}
	size := len(utf16.Encode([]rune(text)))
	if size < min || size > max {
		return "", invalidBody()
	}
	return text, nil
}

// presetEnum 校验 raw 的字符串属于 values，返回原值供固定原子条件处理。
func presetEnum(raw json.RawMessage, values ...string) (string, error) {
	text, e := presetText(raw, 0, 4096, false)
	if e != nil {
		return "", e
	}
	for _, v := range values {
		if text == v {
			return text, nil
		}
	}
	return "", invalidBody()
}

// presetObject 校验 raw 为 JSON 对象，返回边界字段；未知字段的允许范围由调用方明确处理。
func presetObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if len(raw) == 0 || presetNull(raw) || json.Unmarshal(raw, &object) != nil || object == nil {
		return nil, invalidBody()
	}
	return object, nil
}

// presetUUID 校验 raw 的通用 UUID 字符串，nullable 只允许显式 null；返回原大小写文本。
func presetUUID(raw json.RawMessage, nullable bool) (*string, error) {
	if nullable && presetNull(raw) {
		return nil, nil
	}
	value, e := presetText(raw, 1, 100, false)
	if e != nil || !presetUUIDPattern.MatchString(value) {
		return nil, invalidBody()
	}
	return &value, nil
}

// presetArray 校验 raw 为 min/max 长度数组，nullable 只允许原 tagIds 的 null。
func presetArray(raw json.RawMessage, min, max int, nullable bool) ([]json.RawMessage, error) {
	if nullable && presetNull(raw) {
		return nil, nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil || len(items) < min || len(items) > max {
		return nil, invalidBody()
	}
	return items, nil
}

// presetNumber 校验 raw 为有限数值且不小于 0，拒绝 JSON null 和字符串数值。
func presetNumber(raw json.RawMessage) (float64, error) {
	var value float64
	if len(raw) == 0 || presetNull(raw) || json.Unmarshal(raw, &value) != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0, invalidBody()
	}
	return value, nil
}

func validVersionCount(raw json.RawMessage) bool {
	n, err := presetNumber(raw)
	return err == nil && n <= math.MaxInt32 && math.Trunc(n) == n
}

// presetConditions 验证 raw 的完整原子白名单和重复 EXIF 槽；仅 query 子对象按原规则剔除未知字段。
func presetConditions(raw json.RawMessage) (json.RawMessage, error) {
	object, e := presetObject(raw)
	if e != nil || len(object) == 0 {
		return nil, invalidBody()
	}
	var start, end time.Time
	for key, value := range object {
		switch key {
		case "anyOf":
			if _, err := compilePresetGroups(value); err != nil {
				return nil, err
			}
		case "fileName", "directory":
			if e := presetFileRule(key, value); e != nil {
				return nil, e
			}
		case "query":
			q, e := presetObject(value)
			if e != nil {
				return nil, e
			}
			if _, e = presetText(q["value"], 1, 2000, false); e != nil {
				return nil, e
			}
			if _, e = presetEnum(q["type"], "smart", "metadata", "description", "fullPath", "ocr"); e != nil {
				return nil, e
			}
			normalized, e := json.Marshal(map[string]json.RawMessage{"value": q["value"], "type": q["type"]})
			if e != nil {
				return nil, e
			}
			object[key] = normalized
		case "queryAssetId":
			if _, e = presetUUID(value, false); e != nil {
				return nil, e
			}
		case "personIds", "tagIds":
			items, e := presetArray(value, 1, 100, key == "tagIds")
			if e != nil {
				return nil, e
			}
			for _, item := range items {
				if _, e = presetUUID(item, false); e != nil {
					return nil, e
				}
			}
		case "country", "state", "city", "make", "model", "lensModel":
			if _, e = presetText(value, 0, 256, false); e != nil {
				return nil, e
			}
		case "deviceModels":
			items, e := presetArray(value, 1, 50, false)
			if e != nil {
				return nil, e
			}
			for _, item := range items {
				if _, e = presetText(item, 1, 256, false); e != nil {
					return nil, e
				}
			}
		case "takenAfter", "takenBefore":
			text, e := presetText(value, 10, 25, false)
			if e != nil {
				return nil, e
			}
			// 旧规则按整天匹配。带时间的规则保存明确偏移，跨设备重开保持同一瞬间。
			boundary, e := time.Parse("2006-01-02", text)
			if len(text) == 25 || len(text) == 20 {
				if text[16] != ':' || strings.Contains(text, ".") {
					return nil, invalidBody()
				}
				boundary, e = parseSearchDate(text)
			} else if key == "takenBefore" {
				boundary = boundary.Add(24*time.Hour - time.Millisecond)
			}
			if key == "takenAfter" {
				start = boundary
			} else {
				end = boundary
			}
			if e != nil {
				return nil, invalidBody()
			}
		case "isArchive", "isFavorite", "isPanorama":
			if string(bytes.TrimSpace(value)) != "true" {
				return nil, invalidBody()
			}
		case "albumStatus":
			if _, e = presetEnum(value, "in", "notIn"); e != nil {
				return nil, e
			}
		case "mediaType":
			if _, e = presetEnum(value, "image", "video"); e != nil {
				return nil, e
			}
		case "mediaCategory":
			if _, e = presetEnum(value, "phone-video", "screenshot", "iphone-screenshot", "ipad-screenshot", "lightroom-result", "affinity-result", "versions-over-three", "delta-screenshot", "steam-screenshot", "switch-screenshot", "3ds-screenshot"); e != nil {
				return nil, e
			}
		case "geo":
			if _, e := parseGeoCircle(value); e != nil {
				return nil, e
			}
		case "forkShot", "forkPlacement":
			spec, _ := structuredField(key)
			if _, e := parseSearchValue(value, spec, "in"); e != nil {
				return nil, e
			}
		case "pixelSizes":
			if !validPixelSizes(value) {
				return nil, invalidBody()
			}
		case "resolution":
			if _, e = presetEnum(value, "720p", "1080p", "2k", "4k"); e != nil {
				return nil, e
			}
		case "orientation":
			if _, e = presetEnum(value, "landscape", "portrait"); e != nil {
				return nil, e
			}
		case "versionCount":
			if !validVersionCount(value) {
				return nil, invalidBody()
			}
		case "rating":
			if !presetNull(value) {
				n, e := presetNumber(value)
				if e != nil || n > 5 || math.Trunc(n) != n {
					return nil, invalidBody()
				}
			}
		case "exifConditions":
			items, e := presetArray(value, 1, 20, false)
			if e != nil {
				return nil, e
			}
			slots := map[string]bool{}
			for _, item := range items {
				exif, e := presetObject(item)
				if e != nil || len(exif) != 3 {
					return nil, invalidBody()
				}
				field, e := presetEnum(exif["field"], "iso", "fNumber", "exposureTime", "focalLength")
				if e != nil {
					return nil, e
				}
				op, e := presetEnum(exif["operator"], "gt", "gte", "lt", "lte", "eq")
				if e != nil {
					return nil, e
				}
				if _, e = presetNumber(exif["value"]); e != nil {
					return nil, e
				}
				slot := field + ":" + op
				if slots[slot] {
					return nil, invalidBody()
				}
				slots[slot] = true
			}
		default:
			return nil, invalidBody()
		}
	}
	if !start.IsZero() && !end.IsZero() && start.After(end) {
		return nil, invalidBody()
	}
	return json.Marshal(object)
}
