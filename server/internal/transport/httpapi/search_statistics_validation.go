package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"math"
	"strings"
)

// statisticsFields 保持原 StatisticsSearchDto 属性顺序，保证多个问题的顺序不受 Go map 遍历影响。
var statisticsFields = strings.Fields("libraryId type resolution isEncoded isFavorite isMotion isPanorama isPhoneVideo isScreenshot isDeltaScreenshot isSteamScreenshot isSwitchScreenshot isNintendo3dsScreenshot isOffline visibility createdBefore createdAfter updatedBefore updatedAfter trashedBefore trashedAfter takenBefore takenAfter city state country make model deviceModels lensModel isNotInAlbum isInAlbum orientation personIds tagIds albumIds rating ocr description filter")

// structuredStatisticsFields 沿用原严格筛选树的字段顺序；未知根条件保留 unrecognized_keys，未知操作由子对象丢弃。
var structuredStatisticsFields = strings.Fields("id libraryId type visibility isFavorite isMotion resolution orientation isPanorama isPhoneVideo isScreenshot isNintendo3dsScreenshot isSwitchScreenshot isSteamScreenshot isDeltaScreenshot forkIphoneScreenshot forkIpadScreenshot forkLightroomResult forkAffinityResult forkPhotoVersionsOverThree forkVersionCount forkPlacement forkShot forkPixelSize forkGeo isOffline isEncoded hasAlbums hasPeople hasTags city state country make model lensModel description originalFileName originalPath ocr rating fileSizeInBytes iso fNumber focalLength exposureTime takenAt createdAt updatedAt trashedAt personIds tagIds albumIds checksum encodedVideoPath")

// statisticBoundIssue 返回 path 的静态 Zod 边界描述，origin 指定数组、字符串或数值，upper 选择上下界。
func statisticBoundIssue(path []any, origin string, bound float64, upper bool) domain.ValidationIssue {
	yes := true
	issue := domain.ValidationIssue{Code: "too_small", Origin: origin, JSONPath: path, Minimum: &bound, Inclusive: &yes}
	if upper {
		issue.Code = "too_big"
		issue.Minimum = nil
		issue.Maximum = &bound
	}
	relation, word := ">=", "small"
	if upper {
		relation = "<="
		word = "big"
	}
	suffix := ""
	if origin == "array" {
		suffix = " items"
	} else if origin == "string" {
		suffix = " characters"
	}
	if suffix != "" {
		issue.Message = fmt.Sprintf("Too %s: expected %s to have %s%g%s", word, origin, relation, bound, suffix)
	} else {
		issue.Message = fmt.Sprintf("Too %s: expected %s to be %s%g", word, origin, relation, bound)
	}
	return issue
}

// statisticScalarIssues 按 spec 校验 raw 标量，path 可含数组下标；nullable 只允许调用方明确声明的 null。
func statisticScalarIssues(raw json.RawMessage, spec searchFilterSpec, path []any, nullable, nonempty bool) []domain.ValidationIssue {
	if nullable && string(raw) == "null" {
		return nil
	}
	expected := "string"
	if spec.kind == domain.SearchNumber {
		expected = "number"
	} else if spec.kind == domain.SearchBoolean {
		expected = "boolean"
	}
	if len(spec.choices) > 0 {
		var text string
		if json.Unmarshal(raw, &text) != nil || !oneOf(text, spec.choices...) {
			return []domain.ValidationIssue{operationEnumIssue(spec.choices, path)}
		}
		return nil
	}
	if queueJSONType(raw) != expected {
		issue := operationTypeIssue(expected, raw, path)
		if spec.kind == domain.SearchDate {
			received := queueJSONType(raw)
			if received == "null" || received == "array" {
				received = "object"
			}
			issue.Message = "Invalid input: expected ISO 8601 datetime string, received " + received
		}
		return []domain.ValidationIssue{issue}
	}
	if expected != "string" {
		return nil
	}
	var text string
	_ = json.Unmarshal(raw, &text)
	if spec.uuid && !validID(text) {
		return []domain.ValidationIssue{operationUUIDIssue(path)}
	}
	if spec.kind == domain.SearchDate {
		if _, e := parseSearchDate(text); e != nil {
			return []domain.ValidationIssue{{Code: "invalid_format", Origin: "string", Format: "datetime", Pattern: geodataDatePattern, JSONPath: path, Message: "Invalid input: expected ISO 8601 datetime string, received string"}}
		}
	}
	if nonempty && text == "" {
		return []domain.ValidationIssue{statisticBoundIssue(path, "string", 1, false)}
	}
	return nil
}

// statisticListIssues 校验 raw 数组及每项，min/max 只用于原 schema 的显式界限，0 表示没有该界限。
func statisticListIssues(raw json.RawMessage, spec searchFilterSpec, path []any, min, max int, nonempty bool) []domain.ValidationIssue {
	if queueJSONType(raw) != "array" {
		return []domain.ValidationIssue{operationTypeIssue("array", raw, path)}
	}
	var items []json.RawMessage
	_ = json.Unmarshal(raw, &items)
	issues := []domain.ValidationIssue{}
	for i, item := range items {
		p := append(append([]any{}, path...), i)
		issues = append(issues, statisticScalarIssues(item, spec, p, false, nonempty)...)
	}
	if len(items) < min {
		issues = append(issues, statisticBoundIssue(path, "array", float64(min), false))
	}
	if max > 0 && len(items) > max {
		issues = append(issues, statisticBoundIssue(path, "array", float64(max), true))
	}
	return issues
}

// statisticObjectKeys 返回 raw 的原始属性顺序，仅用于严格对象错误；不把属性文本拼接为数据库表达式。
func statisticObjectKeys(raw json.RawMessage) []string {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	_, _ = decoder.Token()
	keys := []string{}
	for decoder.More() {
		key, e := decoder.Token()
		if e != nil {
			break
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			break
		}
		keys = append(keys, key.(string))
	}
	return keys
}

// statisticFilterIssues 校验 raw 筛选分支及可选 OR；root 允许空对象，OR 子分支必须至少有一个条件。
func statisticFilterIssues(raw json.RawMessage, path []any, root bool) []domain.ValidationIssue {
	if queueJSONType(raw) != "object" {
		return []domain.ValidationIssue{operationTypeIssue("object", raw, path)}
	}
	var object map[string]json.RawMessage
	_ = json.Unmarshal(raw, &object)
	issues := []domain.ValidationIssue{}
	for _, field := range structuredStatisticsFields {
		value, ok := object[field]
		if !ok {
			continue
		}
		p := append(append([]any{}, path...), field)
		if queueJSONType(value) != "object" {
			issues = append(issues, operationTypeIssue("object", value, p))
			continue
		}
		spec, _ := structuredField(field)
		if field == "visibility" {
			spec.choices = []string{"archive", "timeline", "hidden", "locked"}
		}
		if spec.kind == domain.SearchDate {
			spec.operators = []string{"eq", "ne", "gt", "gte", "lt", "lte"}
		}
		var operators map[string]json.RawMessage
		_ = json.Unmarshal(value, &operators)
		required := spec.kind == domain.SearchBoolean || oneOf(field, "resolution", "orientation", "ocr")
		found := 0
		for _, op := range spec.operators {
			operand, exists := operators[op]
			if !exists && !required {
				continue
			}
			if exists {
				found++
			}
			at := append(append([]any{}, p...), op)
			scalar := spec
			if scalar.kind == domain.SearchTexts {
				scalar.kind = domain.SearchText
			}
			if field == "forkGeo" && op == "within" {
				// 统计与搜索共用纬度、经度、半径三元组，数值范围交给 parseGeoCircle 校验。
				issues = append(issues, statisticListIssues(operand, scalar, at, 3, 3, false)...)
			} else if oneOf(op, "in", "notIn", "any", "all", "none") {
				issues = append(issues, statisticListIssues(operand, scalar, at, 1, 0, false)...)
			} else {
				issues = append(issues, statisticScalarIssues(operand, scalar, at, spec.nullable && oneOf(op, "eq", "ne"), oneOf(op, "like", "notLike", "startsWith", "endsWith", "matches"))...)
			}
		}
		if found == 0 && !required {
			issues = append(issues, domain.ValidationIssue{Code: "custom", JSONPath: p, Message: "At least one of the following fields is required: " + strings.Join(spec.operators, ", ")})
		}
	}
	if value, ok := object["or"]; ok && root {
		p := append(append([]any{}, path...), "or")
		if queueJSONType(value) != "array" {
			issues = append(issues, operationTypeIssue("array", value, p))
		} else {
			var branches []json.RawMessage
			_ = json.Unmarshal(value, &branches)
			for i, branch := range branches {
				issues = append(issues, statisticFilterIssues(branch, append(append([]any{}, p...), i), false)...)
			}
			if len(branches) == 0 {
				issues = append(issues, statisticBoundIssue(p, "array", 1, false))
			}
		}
	}
	unknown := []string{}
	for _, field := range statisticObjectKeys(raw) {
		// 根级分组由后续 parseSearchBranch 与普通搜索共用校验，子分支仍禁止嵌套。
		if _, ok := structuredField(field); !ok && !(root && oneOf(field, "or", "forkGroups")) {
			unknown = append(unknown, field)
		}
	}
	if len(unknown) > 0 {
		quoted := make([]string, 0, len(unknown))
		for _, key := range unknown {
			b, _ := json.Marshal(key)
			quoted = append(quoted, string(b))
		}
		word := "key"
		if len(unknown) > 1 {
			word = "keys"
		}
		issues = append(issues, domain.ValidationIssue{Code: "unrecognized_keys", Keys: unknown, JSONPath: path, Message: "Unrecognized " + word + ": " + strings.Join(quoted, ", ")})
	} else if !root && len(object) == 0 {
		issues = append(issues, domain.ValidationIssue{Code: "custom", JSONPath: path, Message: "At least one filter condition is required"})
	}
	return issues
}

// statisticsIssues 聚合原统计 DTO 的问题；形状互斥只在字段基础类型有效时运行，不把未知返回选项当统计条件。
func statisticsIssues(raw map[string]json.RawMessage) []domain.ValidationIssue {
	issues := []domain.ValidationIssue{}
	for _, field := range statisticsFields {
		value, ok := raw[field]
		if !ok {
			continue
		}
		path := []any{field}
		if field == "filter" {
			issues = append(issues, statisticFilterIssues(value, path, true)...)
			continue
		}
		nullable := oneOf(field, "libraryId", "city", "state", "country", "make", "model", "lensModel", "tagIds", "rating")
		if nullable && string(value) == "null" {
			continue
		}
		spec := searchFilterSpec{kind: domain.SearchText}
		switch {
		case strings.HasPrefix(field, "is"):
			spec.kind = domain.SearchBoolean
		case field == "type":
			spec.choices = []string{"IMAGE", "VIDEO", "AUDIO", "OTHER"}
		case field == "visibility":
			spec.choices = []string{"archive", "timeline", "hidden", "locked"}
		case field == "resolution":
			spec.choices = []string{"720p", "1080p", "2k", "4k"}
		case field == "orientation":
			spec.choices = []string{"landscape", "portrait"}
		case field == "libraryId":
			spec.uuid = true
		case strings.HasSuffix(field, "Before") || strings.HasSuffix(field, "After"):
			spec.kind = domain.SearchDate
		case oneOf(field, "personIds", "tagIds", "albumIds", "deviceModels"):
			spec.uuid = field != "deviceModels"
			min, max := 0, 0
			if field == "deviceModels" {
				min, max = 1, 50
			}
			issues = append(issues, statisticListIssues(value, spec, path, min, max, field == "deviceModels")...)
			continue
		case field == "rating":
			spec.kind = domain.SearchNumber
			more := statisticScalarIssues(value, spec, path, false, false)
			if len(more) == 0 {
				var n float64
				_ = json.Unmarshal(value, &n)
				if math.Trunc(n) != n {
					more = append(more, domain.ValidationIssue{Code: "invalid_type", Expected: "int", Format: "safeint", JSONPath: path, Message: "Invalid input: expected int, received number"})
				} else if n < 1 {
					more = append(more, statisticBoundIssue(path, "number", 1, false))
				} else if n > 5 {
					more = append(more, statisticBoundIssue(path, "number", 5, true))
				}
			}
			issues = append(issues, more...)
			continue
		}
		issues = append(issues, statisticScalarIssues(value, spec, path, nullable, false)...)
	}
	// 原 superRefine 不在 invalid_type 等中断问题之后运行；数值界限等继续性问题仍允许互斥问题。
	abort := false
	for _, issue := range issues {
		abort = abort || oneOf(issue.Code, "invalid_type", "invalid_value", "unrecognized_keys")
	}
	if _, ok := raw["filter"]; ok && !abort {
		for _, field := range statisticsFields {
			if field != "filter" {
				if _, exists := raw[field]; exists {
					issues = append(issues, domain.ValidationIssue{Code: "custom", JSONPath: []any{field}, Message: "Deprecated field " + field + " cannot be combined with filter"})
				}
			}
		}
	}
	return issues
}
