package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"strings"
)

// assetOperationRoutes 注册原统计、批量上传预检和按资产触发任务入口；不新增权限或协议字段。
func (s *Server) assetOperationRoutes(r chi.Router) {
	s.route(r, "GET", "/api/assets/statistics", "asset.statistics", false, s.ownAssetStatistics)
	s.route(r, "POST", "/api/assets/bulk-upload-check", "asset.upload", false, s.bulkUploadCheck)
	s.route(r, "POST", "/api/assets/jobs", "job.create", false, s.runAssetJobs)
}

// operationTypeIssue 返回原 expected/received 明细，path 中允许原 JSON 数字下标，不回显输入值。
func operationTypeIssue(expected string, raw json.RawMessage, path []any) domain.ValidationIssue {
	return domain.ValidationIssue{Code: "invalid_type", Expected: expected, JSONPath: path, Message: "Invalid input: expected " + expected + ", received " + queueJSONType(raw)}
}

// operationUUIDIssue 返回原 v4 UUID 明细，path 可定位数组项。
func operationUUIDIssue(path []any) domain.ValidationIssue {
	return domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "uuid", Pattern: "/^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-4[0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12})$/", JSONPath: path, Message: "Invalid UUID"}
}

// operationEnumIssue 保留 values 原顺序和静态消息，path 仅表示协议字段，不包含用户数据。
func operationEnumIssue(values []string, path []any) domain.ValidationIssue {
	return domain.ValidationIssue{Code: "invalid_value", Values: values, JSONPath: path, Message: "Invalid option: expected one of \"" + strings.Join(values, "\"|\"") + "\""}
}

// bulkUploadCheck 校验 r 的对象/数组/字符串边界，保留任意客户端 ID 和校验串；actor 来自上传 scope 门禁。
func (s *Server) bulkUploadCheck(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var raw json.RawMessage
	if e := decode(r, &raw); e != nil {
		return e
	}
	if queueJSONType(raw) != "object" {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
	}
	var object map[string]json.RawMessage
	_ = json.Unmarshal(raw, &object)
	issues := []domain.ValidationIssue{}
	items := []domain.UploadCheckItem{}
	if queueJSONType(object["assets"]) != "array" {
		issues = append(issues, operationTypeIssue("array", object["assets"], []any{"assets"}))
	} else {
		var rows []json.RawMessage
		_ = json.Unmarshal(object["assets"], &rows)
		for i, row := range rows {
			if queueJSONType(row) != "object" {
				issues = append(issues, operationTypeIssue("object", row, []any{"assets", i}))
				continue
			}
			var fields map[string]json.RawMessage
			_ = json.Unmarshal(row, &fields)
			item := domain.UploadCheckItem{}
			for _, key := range []string{"id", "checksum"} {
				if queueJSONType(fields[key]) != "string" {
					issues = append(issues, operationTypeIssue("string", fields[key], []any{"assets", i, key}))
					continue
				}
				var value string
				_ = json.Unmarshal(fields[key], &value)
				if key == "id" {
					item.ID = value
				} else {
					item.Checksum = value
				}
			}
			items = append(items, item)
		}
	}
	if e := hlsValidation(issues); e != nil {
		return e
	}
	results, e := s.media.BulkCheck(r.Context(), actor, items)
	if e != nil {
		return e
	}
	writeJSON(w, 200, struct {
		Results []domain.UploadCheckResult `json:"results"`
	}{results})
	return nil
}

// ownAssetStatistics 校验 r 的原三种过滤，actor 只统计本人资产，locked 提升判断由应用执行。
func (s *Server) ownAssetStatistics(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	query := domain.AssetStatisticsQuery{}
	values := r.URL.Query()
	issues := []domain.ValidationIssue{}
	for _, key := range []string{"visibility", "isFavorite", "isTrashed"} {
		items, exists := values[key]
		if !exists {
			continue
		}
		if key == "visibility" {
			allowed := []string{"archive", "timeline", "hidden", "locked"}
			found := false
			if len(items) == 1 {
				for _, name := range allowed {
					if name == items[0] {
						found = true
					}
				}
			}
			if !found {
				issues = append(issues, operationEnumIssue(allowed, []any{key}))
			} else {
				value := items[0]
				query.Visibility = &value
			}
			continue
		}
		if len(items) != 1 {
			issues = append(issues, domain.ValidationIssue{Code: "invalid_type", Expected: "string", JSONPath: []any{key}, Message: "Invalid input: expected string, received array"})
			continue
		}
		if items[0] != "true" && items[0] != "false" {
			issue := operationEnumIssue([]string{"true", "false"}, []any{key})
			issue.Expected = "stringbool"
			issues = append(issues, issue)
			continue
		}
		value := items[0] == "true"
		if key == "isFavorite" {
			query.Favorite = &value
		} else {
			query.Trashed = value
		}
	}
	if e := hlsValidation(issues); e != nil {
		return e
	}
	stats, e := s.identity.OwnAssetStatistics(r.Context(), actor, query)
	if e != nil {
		return e
	}
	writeJSON(w, 200, stats)
	return nil
}

// runAssetJobs 校验 r 的完整资产数组和任务枚举；空数组合法，混合越权批次在任何记账/入队前拒绝。
func (s *Server) runAssetJobs(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var raw json.RawMessage
	if e := decode(r, &raw); e != nil {
		return e
	}
	if queueJSONType(raw) != "object" {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	issues := []domain.ValidationIssue{}
	request := domain.AssetTaskRequest{}
	if queueJSONType(fields["assetIds"]) != "array" {
		issues = append(issues, operationTypeIssue("array", fields["assetIds"], []any{"assetIds"}))
	} else {
		var rows []json.RawMessage
		_ = json.Unmarshal(fields["assetIds"], &rows)
		for i, row := range rows {
			if queueJSONType(row) != "string" {
				issues = append(issues, operationTypeIssue("string", row, []any{"assetIds", i}))
				continue
			}
			var id string
			_ = json.Unmarshal(row, &id)
			if !validID(id) {
				issues = append(issues, operationUUIDIssue([]any{"assetIds", i}))
			}
			request.AssetIDs = append(request.AssetIDs, id)
		}
	}
	_ = json.Unmarshal(fields["name"], &request.Name)
	allowed := []string{"refresh-faces", "refresh-metadata", "regenerate-thumbnail", "transcode-video"}
	found := false
	for _, name := range allowed {
		if name == request.Name {
			found = true
		}
	}
	if !found {
		issues = append(issues, operationEnumIssue(allowed, []any{"name"}))
	}
	if e := hlsValidation(issues); e != nil {
		return e
	}
	if e := s.assetOperations.Run(r.Context(), actor, request); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}
