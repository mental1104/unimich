package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
	"unicode/utf16"
)

// smartBaseField 只保留官方 SmartSearchDto 继承的原平铺条件与返回选项，未知字段按原对象剥离。
func smartBaseField(field string) bool {
	return oneOf(field, "withDeleted", "withExif", "size") || statisticsField(field) && !oneOf(field, "description", "filter")
}

// smartInt 校验原 z.int().min()/可选 max，安全整数错误仍继续原显式范围检查。
func smartInt(raw json.RawMessage, field string, min float64, max *float64) (float64, []domain.ValidationIssue) {
	upper := float64(9007199254740991)
	if max != nil {
		upper = *max
	}
	value, issues := futoInteger(raw, []any{field}, min, upper)
	if len(issues) > 0 && issues[0].Origin == "int" {
		if value < min {
			issues = append(issues, statisticBoundIssue([]any{field}, "number", min, false))
		}
		if max != nil && value > *max {
			issues = append(issues, statisticBoundIssue([]any{field}, "number", *max, true))
		}
	}
	return value, issues
}

// smartText 校验原可选字符串，trim 仅应用于 query；min/max 为 UTF-16 单元边界，0 表示未声明。
func smartText(raw json.RawMessage, field string, trim bool, min, max int) (*string, []domain.ValidationIssue) {
	if queueJSONType(raw) != "string" {
		return nil, []domain.ValidationIssue{operationTypeIssue("string", raw, []any{field})}
	}
	var value string
	_ = json.Unmarshal(raw, &value)
	if trim {
		value = strings.Trim(value, "\u0009\u000a\u000b\u000c\u000d \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
	}
	length := len(utf16.Encode([]rune(value)))
	issues := []domain.ValidationIssue{}
	if min > 0 && length < min {
		issues = append(issues, statisticBoundIssue([]any{field}, "string", float64(min), false))
	}
	if max > 0 && length > max {
		issues = append(issues, statisticBoundIssue([]any{field}, "string", float64(max), true))
	}
	return &value, issues
}

// smartAbort 保留 Zod non-continuable 问题对对象 refine 的短路，不因边界错误阻止可继续的 refine。
func smartAbort(issues []domain.ValidationIssue) bool {
	for _, issue := range issues {
		if oneOf(issue.Code, "invalid_type", "invalid_value", "unrecognized_keys") {
			return true
		}
	}
	return false
}

// canonicalSmartScalar 保留原 DTO 输出数值与日期；摘要不能使用带时区原文或负零的 JSON 拼写。
func canonicalSmartScalar(raw json.RawMessage, kind domain.SearchValueKind) (json.RawMessage, error) {
	if string(raw) == "null" {
		return raw, nil
	}
	if kind == domain.SearchDate {
		var value string
		if json.Unmarshal(raw, &value) != nil {
			return nil, invalidBody()
		}
		date, e := parseSearchDate(value)
		if e != nil {
			return nil, e
		}
		return domain.FutoJSON(date.UTC().Format("2006-01-02T15:04:05.000Z"))
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil, invalidBody()
	}
	if number, ok := value.(float64); ok && number == 0 {
		value = float64(0)
	}
	if list, ok := value.([]any); ok {
		for index, item := range list {
			if number, ok := item.(float64); ok && number == 0 {
				list[index] = float64(0)
			}
		}
	}
	return domain.FutoJSON(value)
}

// canonicalSmartFilter 按原严格 schema 字段/操作顺序编码已验证筛选，仅摘要使用，不作为数据库语句。
func canonicalSmartFilter(raw json.RawMessage, root bool) (json.RawMessage, error) {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return nil, invalidBody()
	}
	fields := []json.RawMessage{}
	for _, field := range structuredStatisticsFields {
		value, exists := object[field]
		if !exists {
			continue
		}
		spec, _ := structuredField(field)
		operators := spec.operators
		if spec.kind == domain.SearchDate {
			operators = []string{"eq", "ne", "gt", "gte", "lt", "lte"}
		}
		var values map[string]json.RawMessage
		_ = json.Unmarshal(value, &values)
		parts := []json.RawMessage{}
		for _, op := range operators {
			operand, ok := values[op]
			if !ok {
				continue
			}
			normalized, e := canonicalSmartScalar(operand, spec.kind)
			if e != nil {
				return nil, e
			}
			key, _ := domain.FutoJSON(op)
			parts = append(parts, json.RawMessage("{"+string(key)+":"+string(normalized)+"}"))
		}
		node, e := domain.MergeFutoJSON(parts...)
		if e != nil {
			return nil, e
		}
		key, _ := domain.FutoJSON(field)
		fields = append(fields, json.RawMessage("{"+string(key)+":"+string(node)+"}"))
	}
	if branches, ok := object["or"]; root && ok {
		var values []json.RawMessage
		_ = json.Unmarshal(branches, &values)
		normalized := make([]json.RawMessage, 0, len(values))
		for _, branch := range values {
			value, e := canonicalSmartFilter(branch, false)
			if e != nil {
				return nil, e
			}
			normalized = append(normalized, value)
		}
		raw, e := domain.FutoJSON(normalized)
		if e != nil {
			return nil, e
		}
		fields = append(fields, json.RawMessage(`{"or":`+string(raw)+`}`))
	}
	return domain.MergeFutoJSON(fields...)
}

// smartUnknownIssue 按原 JSON 对象键顺序（去重/整数键排前）生成严格 Fork 根对象错误。
func smartUnknownIssue(raw json.RawMessage, allowed []string) []domain.ValidationIssue {
	ordered, e := domain.MergeFutoJSON(raw)
	if e != nil {
		return nil
	}
	unknown := []string{}
	quoted := []string{}
	for _, key := range statisticObjectKeys(ordered) {
		if !oneOf(key, allowed...) {
			unknown = append(unknown, key)
			value, _ := domain.FutoJSON(key)
			quoted = append(quoted, string(value))
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	word := "key"
	if len(unknown) > 1 {
		word = "keys"
	}
	return []domain.ValidationIssue{{Code: "unrecognized_keys", Keys: unknown, JSONPath: []any{}, Message: "Unrecognized " + word + ": " + strings.Join(quoted, ", ")}}
}

// parseSmartRequest 复现两个既有 DTO：官方允许平铺/结构化且剥离未知键，Fork 只接受严格结构化与唯一查询源。
func parseSmartRequest(body json.RawMessage, fork bool) (domain.SmartSearchRequest, error) {
	out := domain.SmartSearchRequest{Fork: fork}
	if queueJSONType(body) != "object" {
		return out, hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", body, []any{})})
	}
	var input map[string]json.RawMessage
	if json.Unmarshal(body, &input) != nil {
		return out, invalidBody()
	}
	raw := map[string]json.RawMessage{}
	for key, value := range input {
		if smartBaseField(key) || (!fork && key == "forkAlbumBrowse") {
			raw[key] = value
		}
	}
	issues := []domain.ValidationIssue{}
	maxSize := float64(1000)
	size := float64(100)
	withExif := false
	if fork {
		size = 60
		withExif = true
		raw = map[string]json.RawMessage{}
	} else {
		base := map[string]json.RawMessage{}
		for key, value := range raw {
			if key != "size" {
				base[key] = value
			}
		}
		issues = sampleSearchIssues(base, false)
		if value, ok := raw["size"]; ok {
			value, more := smartInt(value, "size", 1, &maxSize)
			size = value
			issues = append(issues, more...)
		}
	}
	if value, ok := input["query"]; ok {
		min, max := 0, 0
		if fork {
			min, max = 1, 2000
		}
		text, more := smartText(value, "query", true, min, max)
		out.Query = text
		issues = append(issues, more...)
	}
	if value, ok := input["queryAssetId"]; ok {
		if queueJSONType(value) != "string" {
			issues = append(issues, operationTypeIssue("string", value, []any{"queryAssetId"}))
		} else {
			var id string
			_ = json.Unmarshal(value, &id)
			out.AssetID = &id
			if !validID(id) {
				issues = append(issues, operationUUIDIssue([]any{"queryAssetId"}))
			}
		}
	}
	if value, ok := input["language"]; ok {
		min, max := 0, 0
		if fork {
			min, max = 1, 100
		}
		text, more := smartText(value, "language", false, min, max)
		out.Language = text
		issues = append(issues, more...)
	}
	if !fork {
		if value, ok := input["page"]; ok {
			page, more := smartInt(value, "page", 1, nil)
			issues = append(issues, more...)
			if len(more) == 0 {
				n := int64(page)
				out.LegacyPage = &n
				raw["page"] = value
			}
		}
	}
	filter, hasFilter := input["filter"]
	if hasFilter {
		issues = append(issues, statisticFilterIssues(filter, []any{"filter"}, true)...)
	} else if fork {
		filter = json.RawMessage(`{}`)
		hasFilter = true
	}
	if fork {
		if value, ok := input["size"]; ok {
			value, more := smartInt(value, "size", 1, &maxSize)
			size = value
			issues = append(issues, more...)
		}
		if value, ok := input["cursor"]; ok {
			text, more := smartText(value, "cursor", false, 1, 4096)
			out.Continuation = text
			issues = append(issues, more...)
		}
		if value, ok := input["withExif"]; ok {
			issues = append(issues, statisticScalarIssues(value, searchFilterSpec{kind: domain.SearchBoolean}, []any{"withExif"}, false, false)...)
			_ = json.Unmarshal(value, &withExif)
		}
		issues = append(issues, smartUnknownIssue(body, []string{"query", "queryAssetId", "language", "filter", "size", "cursor", "withExif"})...)
		if !smartAbort(issues) && ((out.Query != nil) == (out.AssetID != nil)) {
			issues = append(issues, domain.ValidationIssue{Code: "custom", JSONPath: []any{"query"}, Message: "Provide exactly one query or queryAssetId"})
		}
	} else if hasFilter && !smartAbort(issues) {
		for _, field := range append(append([]string{}, statisticsFields...), "withDeleted") {
			if oneOf(field, "description", "filter") {
				continue
			}
			if _, exists := raw[field]; exists {
				issues = append(issues, domain.ValidationIssue{Code: "custom", JSONPath: []any{field}, Message: "Deprecated field " + field + " cannot be combined with filter"})
			}
		}
	}
	if len(issues) > 0 {
		return out, hlsValidation(issues)
	}
	if hasFilter {
		out.IsStructured = true
		values := map[string]json.RawMessage{"filter": filter}
		value, _ := domain.FutoJSON(int64(size))
		values["size"] = value
		if fork {
			value, _ = domain.FutoJSON(withExif)
			values["withExif"] = value
		} else {
			if value, ok := raw["withExif"]; ok {
				values["withExif"] = value
			}
			if value, ok := raw["page"]; ok {
				values["page"] = value
			}
		}
		if browse, ok := raw["forkAlbumBrowse"]; ok {
			values["forkAlbumBrowse"] = browse
		}
		parsed, e := parseStructuredSearch(values)
		if e != nil {
			return out, e
		}
		out.Structured = parsed
		out.FilterJSON, e = canonicalSmartFilter(filter, true)
		return out, e
	}
	raw["size"], _ = domain.FutoJSON(int64(size))
	parsed, e := parseLegacyMetadata(raw)
	out.Legacy = parsed
	return out, e
}
