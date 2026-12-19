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
	filter, e := parseStatisticsFilter(body)
	if e != nil {
		return e
	}
	cache := actor.SharedLink == nil && r.Header.Get("X-Unimich-Album-Count") == "1"
	var total int64
	if filter.Structured != nil {
		filter.Structured.CacheAlbumCount = cache
		total, e = s.search.StructuredStatistics(r.Context(), actor, *filter.Structured)
	} else {
		filter.Legacy.CacheAlbumCount = cache
		total, e = s.search.LegacyStatistics(r.Context(), actor, *filter.Legacy)
	}
	if e != nil {
		return e
	}
	writeJSON(w, 200, struct {
		Total int64 `json:"total"`
	}{Total: total})
	return nil
}

func parseStatisticsFilter(body json.RawMessage) (domain.AlbumMediaFilter, error) {
	var result domain.AlbumMediaFilter
	if queueJSONType(body) != "object" {
		return result, hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", body, []any{})})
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
		return result, e
	}

	if _, ok := raw["filter"]; ok {
		q, e := parseStructuredSearch(raw)
		if e != nil {
			return result, e
		}
		result.Structured = &q
	} else {
		q, e := parseLegacyMetadata(raw)
		if e != nil {
			return result, e
		}
		result.Legacy = &q
	}
	return result, nil
}

// 保持请求顺序，null 表示单项失败，不与没有匹配的相簿混淆。
func (s *Server) albumMedia(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	var body json.RawMessage
	if err := decode(r, &body); err != nil {
		return err
	}
	var inputs []json.RawMessage
	if json.Unmarshal(body, &inputs) != nil || len(inputs) == 0 || len(inputs) > 128 {
		return invalidBody()
	}
	filters := make([]domain.AlbumMediaFilter, len(inputs))
	for i, raw := range inputs {
		if f, err := parseStatisticsFilter(raw); err == nil {
			filters[i] = f
		}
	}
	out, err := s.search.AlbumMedia(r.Context(), actor, filters)
	if err != nil {
		return err
	}
	writeJSON(w, 200, out)
	return nil
}
