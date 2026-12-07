package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// activityUUID 校验原Activity DTO的v4 UUID，optional只跳过未提供字段，不接受null或数组。
func activityUUID(raw json.RawMessage, name string, optional bool) (*string, []domain.ValidationIssue) {
	if optional && len(raw) == 0 {
		return nil, nil
	}
	path := []any{name}
	if queueJSONType(raw) != "string" {
		return nil, []domain.ValidationIssue{operationTypeIssue("string", raw, path)}
	}
	var value string
	_ = json.Unmarshal(raw, &value)
	if !validID(value) {
		return &value, []domain.ValidationIssue{operationUUIDIssue(path)}
	}
	return &value, nil
}

// activityEnum 保留原Zod枚举顺序与invalid_value，不把缺失枚举误报成普通字符串错误。
func activityEnum(raw json.RawMessage, name string, values []string, optional bool) (*string, []domain.ValidationIssue) {
	if optional && len(raw) == 0 {
		return nil, nil
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || !oneOf(value, values...) {
		return nil, []domain.ValidationIssue{operationEnumIssue(values, []any{name})}
	}
	return &value, nil
}

// activityQuery 按原基础/搜索DTO字段顺序聚合r的查询错误，statistics只读取基础DTO；重复键保留数组类型。
func activityQuery(r *http.Request, statistics bool) (domain.ActivityQuery, error) {
	object := map[string]json.RawMessage{}
	for k, values := range r.URL.Query() {
		var value any = values
		if len(values) == 1 {
			value = values[0]
		}
		object[k], _ = json.Marshal(value)
	}
	issues := []domain.ValidationIssue{}
	album, found := activityUUID(object["albumId"], "albumId", false)
	issues = append(issues, found...)
	asset, found := activityUUID(object["assetId"], "assetId", true)
	issues = append(issues, found...)
	result := domain.ActivityQuery{AssetID: asset}
	if album != nil {
		result.AlbumID = *album
	}
	if !statistics {
		kind, more := activityEnum(object["type"], "type", []string{"comment", "like"}, true)
		issues = append(issues, more...)
		if kind != nil {
			liked := *kind == "like"
			result.Liked = &liked
		}
		level, more := activityEnum(object["level"], "level", []string{"album", "asset"}, true)
		issues = append(issues, more...)
		if level != nil {
			result.AlbumOnly = *level == "album"
		}
		user, more := activityUUID(object["userId"], "userId", true)
		issues = append(issues, more...)
		result.UserID = user
	}
	if len(issues) > 0 {
		return result, hlsValidation(issues)
	}
	return result, nil
}

// activityCreateInput 校验真实JSON类型、全部字段及两条comment refine；未知字段按原DTO忽略。
// 基础类型失败时不运行依赖已解析值的refine，避免多报或丢失原错误数组。
func activityCreateInput(r *http.Request) (domain.ActivityCreate, error) {
	var raw json.RawMessage
	if err := decode(r, &raw); err != nil {
		return domain.ActivityCreate{}, err
	}
	if queueJSONType(raw) != "object" {
		return domain.ActivityCreate{}, hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
	}
	var object map[string]json.RawMessage
	_ = json.Unmarshal(raw, &object)
	issues := []domain.ValidationIssue{}
	album, more := activityUUID(object["albumId"], "albumId", false)
	issues = append(issues, more...)
	asset, more := activityUUID(object["assetId"], "assetId", true)
	issues = append(issues, more...)
	kind, more := activityEnum(object["type"], "type", []string{"comment", "like"}, false)
	issues = append(issues, more...)
	var comment *string
	if value := object["comment"]; len(value) > 0 {
		if queueJSONType(value) != "string" {
			issues = append(issues, operationTypeIssue("string", value, []any{"comment"}))
		} else {
			_ = json.Unmarshal(value, &comment)
		}
	}
	refine := true
	for _, issue := range issues {
		if issue.Code == "invalid_type" || issue.Code == "invalid_value" {
			refine = false
		}
	}
	if refine {
		// Zod字符串格式问题可继续refine，类型/枚举问题则不能；JS trim包含BOM但不包含NEL。
		if *kind == "comment" && (comment == nil || strings.TrimFunc(*comment, func(c rune) bool { return (unicode.IsSpace(c) && c != '\u0085') || c == '\ufeff' }) == "") {
			issues = append(issues, domain.ValidationIssue{Code: "custom", JSONPath: []any{"comment"}, Message: "Comment is required when type is COMMENT"})
		}
		if *kind != "comment" && comment != nil && *comment != "" {
			issues = append(issues, domain.ValidationIssue{Code: "custom", JSONPath: []any{"comment"}, Message: "Comment must not be provided when type is not COMMENT"})
		}
	}
	if len(issues) > 0 {
		return domain.ActivityCreate{}, hlsValidation(issues)
	}
	return domain.ActivityCreate{AlbumID: *album, AssetID: asset, Comment: comment, Liked: *kind == "like"}, nil
}
