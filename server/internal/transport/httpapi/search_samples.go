package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"math"
	"net/http"
	"strings"
)

// sampleSearchField 限定原随机/大文件 DTO 的根字段；大文件不声明 filter/人物/stack，随机允许两种筛选。
func sampleSearchField(field string, large bool) bool {
	if oneOf(field, "size", "withDeleted", "withExif") {
		return true
	}
	if large && field == "minFileSize" {
		return true
	}
	if !large && oneOf(field, "withPeople", "withStacked") {
		return true
	}
	return statisticsField(field) && field != "description" && (!large || field != "filter")
}

// sampleSearchIssues 在原 schema 顺序校验额外返回选项和 size，基础条件复用统计相同的规则。
func sampleSearchIssues(raw map[string]json.RawMessage, large bool) []domain.ValidationIssue {
	base := map[string]json.RawMessage{}
	for field, value := range raw {
		if field != "filter" {
			base[field] = value
		}
	}
	issues := statisticsIssues(base)
	for _, field := range []string{"withDeleted", "withExif"} {
		if value, ok := raw[field]; ok {
			issues = append(issues, statisticScalarIssues(value, searchFilterSpec{kind: domain.SearchBoolean}, []any{field}, false, false)...)
		}
	}
	if value, ok := raw["size"]; ok {
		_, more := futoInteger(value, []any{"size"}, 1, 1000)
		issues = append(issues, more...)
	}
	for _, field := range []string{"withStacked", "withPeople"} {
		if value, ok := raw[field]; ok {
			issues = append(issues, statisticScalarIssues(value, searchFilterSpec{kind: domain.SearchBoolean}, []any{field}, false, false)...)
		}
	}
	if !large {
		if filter, ok := raw["filter"]; ok {
			// filter 在原随机 schema 的末尾；先完成基础字段和返回选项，随后才聚合树与互斥错误。
			issues = append(issues, statisticFilterIssues(filter, []any{"filter"}, true)...)
			abort := false
			for _, issue := range issues {
				abort = abort || oneOf(issue.Code, "invalid_type", "invalid_value", "unrecognized_keys")
			}
			if !abort {
				for _, field := range append(append([]string{}, statisticsFields...), "withDeleted") {
					if oneOf(field, "description", "filter") {
						continue
					}
					if _, exists := raw[field]; exists {
						issues = append(issues, domain.ValidationIssue{Code: "custom", JSONPath: []any{field}, Message: "Deprecated field " + field + " cannot be combined with filter"})
					}
				}
			}
		}
	}
	return issues
}

// writeSampleAssets 将 rows 按 actor 映射为原平铺数组，保留随机/大文件未加载 stack、owner 和 tags 的省略行为。
func writeSampleAssets(w http.ResponseWriter, rows []domain.AssetDetail, actor domain.Actor) {
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, citySearchAssetResponse{searchAssetResponse: searchAssetResponse{assetResponse: assetDTO(row, actor)}})
	}
	writeJSON(w, 200, out)
}

func parseShuffleCursor(raw json.RawMessage) (*domain.ShuffleCursor, error) {
	if raw == nil {
		return nil, nil
	}
	var input struct {
		Seed  *uint32
		After string
	}
	if json.Unmarshal(raw, &input) != nil || input.Seed == nil || (input.After != "" && !validID(input.After)) {
		return nil, invalidBody()
	}
	return &domain.ShuffleCursor{Seed: *input.Seed, After: input.After}, nil
}

// 未指定 forkShuffle 的旧客户端继续独立抽样，Web 使用稳定游标翻页。
func (s *Server) searchRandom(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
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
		if sampleSearchField(field, false) {
			raw[field] = value
		}
	}
	if e := hlsValidation(sampleSearchIssues(raw, false)); e != nil {
		return e
	}
	var rows []domain.AssetDetail
	ratings, err := parseRatingsQuery(r)
	if err != nil || (actor.SharedLink != nil && len(ratings) > 0) {
		return invalidBody()
	}

	cursor, err := parseShuffleCursor(input["forkShuffle"])
	if err != nil || (cursor != nil && (actor.SharedLink != nil || raw["filter"] != nil)) {
		return invalidBody()
	}
	if _, ok := raw["filter"]; ok {
		q, e := parseStructuredSearch(raw)
		if e != nil {
			return e
		}
		q.Ratings = ratings
		rows, e = s.search.StructuredRandom(r.Context(), actor, q)
		if e != nil {
			return e
		}
	} else {
		q, e := parseLegacyMetadata(raw)
		if e != nil {
			return e
		}
		q.Ratings = ratings
		q.Shuffle = cursor
		if exclusions, ok := input["forkExclusions"]; ok {
			if actor.SharedLink != nil {
				return invalidBody()
			}
			q.Exclusions, e = parseTimelineExclusions(exclusions)
			if e != nil {
				return e
			}
		}
		rows, e = s.search.LegacyRandom(r.Context(), actor, q)
		if e != nil {
			return e
		}
	}
	writeSampleAssets(w, rows, actor)
	return nil
}

// largeQueryInteger 沿用 Query DTO 的 Number coercion；raw 是原单值或重复数组，返回标准化 JSON 数字及整数问题。
func largeQueryInteger(raw json.RawMessage, field string, min, max float64) (json.RawMessage, []domain.ValidationIssue) {
	var text string
	valid := json.Unmarshal(raw, &text) == nil
	number, e := timelineNumber(text)
	if !valid || e != nil {
		received, message := "NaN", "Invalid input: expected number, received NaN"
		if valid && oneOf(strings.TrimSpace(text), "Infinity", "+Infinity", "-Infinity") {
			received = "Infinity"
			message = "Invalid input: expected number, received number"
		}
		return nil, []domain.ValidationIssue{{Code: "invalid_type", Expected: "number", Received: received, JSONPath: []any{field}, Message: message}}
	}
	normalized, _ := json.Marshal(number)
	_, issues := futoInteger(normalized, []any{field}, min, max)
	return normalized, issues
}

// searchLargeAssets 只读取原 Query DTO，size/minFileSize 做数值转换，其余布尔值仍严格要求 JSON boolean。
func (s *Server) searchLargeAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	raw := map[string]json.RawMessage{}
	for field := range r.URL.Query() {
		if sampleSearchField(field, true) {
			raw[field] = searchQueryValue(r, field)
		}
	}
	issues := []domain.ValidationIssue{}
	for _, field := range []string{"size", "minFileSize"} {
		if value, ok := raw[field]; ok {
			min, max := float64(1), float64(1000)
			if field == "minFileSize" {
				min, max = 0, 9007199254740991
			}
			normalized, more := largeQueryInteger(value, field, min, max)
			raw[field] = normalized
			issues = append(issues, more...)
		}
	}
	// 数值转换失败时仍继续基础字段校验，但不重复为 size 添加同一问题。
	validation := map[string]json.RawMessage{}
	for field, value := range raw {
		if field != "size" && field != "minFileSize" {
			validation[field] = value
		}
	}
	issues = append(sampleSearchIssues(validation, true), issues...)
	if e := hlsValidation(issues); e != nil {
		return e
	}
	minimum := int64(0)
	if value, ok := raw["minFileSize"]; ok {
		var number float64
		_ = json.Unmarshal(value, &number)
		minimum = int64(math.Trunc(number))
		delete(raw, "minFileSize")
	}
	q, e := parseLegacyMetadata(raw)
	if e != nil {
		return e
	}
	rows, e := s.search.Large(r.Context(), actor, q, minimum)
	if e != nil {
		return e
	}
	writeSampleAssets(w, rows, actor)
	return nil
}
