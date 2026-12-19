package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
)

// statisticsField 只保留原 StatisticsSearchDto 声明的字段；分页、结果关联和资产详情字段按原 schema 丢弃。
func statisticsField(field string) bool {
	return field == "filter" || (legacySearchField(field) && !oneOf(field, "withDeleted", "id", "checksum", "originalFileName", "originalPath", "previewPath", "thumbnailPath", "encodedVideoPath", "order"))
}

// searchStatistics 为 actor 验证两种原统计形状，执行全量 count 并保留 {total:0}，不借用分页结果数量。
func (s *Server) searchStatistics(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body json.RawMessage
	if e := decode(r, &body); e != nil {
		return e
	}
	if queueJSONType(body) != "object" {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", body, []any{})})
	}
	var input map[string]json.RawMessage
	_ = json.Unmarshal(body, &input)
	raw := map[string]json.RawMessage{}
	for field, value := range input {
		if statisticsField(field) {
			raw[field] = value
		}
	}
	if e := hlsValidation(statisticsIssues(raw)); e != nil {
		return e
	}
	// 仅相簿缩略图和总数排序选择缓存。共享链接始终实时统计。
	cache := actor.SharedLink == nil && r.Header.Get("X-Unimich-Album-Count") == "1"
	var total int64
	if _, ok := raw["filter"]; ok {
		query, e := parseStructuredSearch(raw)
		if e != nil {
			return e
		}
		query.CacheAlbumCount = cache
		total, e = s.search.StructuredStatistics(r.Context(), actor, query)
		if e != nil {
			return e
		}
	} else {
		query, e := parseLegacyMetadata(raw)
		if e != nil {
			return e
		}
		query.CacheAlbumCount = cache
		total, e = s.search.LegacyStatistics(r.Context(), actor, query)
		if e != nil {
			return e
		}
	}
	writeJSON(w, 200, struct {
		Total int64 `json:"total"`
	}{Total: total})
	return nil
}
