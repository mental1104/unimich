package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// geodataDatePattern 仅用于原 Zod 错误明细；实际校验复用已有 ISO 日期解析器。
const geodataDatePattern = `/^(?:(?:\d\d[2468][048]|\d\d[13579][26]|\d\d0[48]|[02468][048]00|[13579][26]00)-02-29|\d{4}-(?:(?:0[13578]|1[02])-(?:0[1-9]|[12]\d|3[01])|(?:0[469]|11)-(?:0[1-9]|[12]\d|30)|(?:02)-(?:0[1-9]|1\d|2[0-8])))T(?:(?:[01]\d|2[0-3]):[0-5]\d(?::[0-5]\d(?:\.\d+)?)?(?:Z|([+-](?:[01]\d|2[0-3]):[0-5]\d)))$/`

// geodataRoutes 注册原四个地图入口及原地点搜索，保留 scope 与目录 Cache-Control。
func (s *Server) geodataRoutes(r chi.Router) {
	s.route(r, "GET", "/api/map/fork/localized-names", "map.search", false, s.localizedNames)
	s.route(r, "GET", "/api/map/fork/search-places", "map.search", false, s.placeSearch(true))
	s.route(r, "GET", "/api/map/markers", "map.read", false, s.mapMarkers)
	s.route(r, "GET", "/api/map/reverse-geocode", "map.search", false, s.reverseGeocode)
	s.route(r, "GET", "/api/search/places", "asset.read", false, s.placeSearch(false))
}

// localizedNames 向 w 返回当前数据库目录，actor 已通过地图搜索权限；读取失败不伪造空数组。
func (s *Server) localizedNames(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, e := s.geodata.Names(r.Context())
	if e != nil {
		return e
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	writeJSON(w, 200, rows)
	return nil
}

// queryGeodataString 从 r 读取原单字符串 name；缺失和数组保留原 Zod type 明细，不把空字符串当缺失。
func queryGeodataString(r *http.Request, name string) (string, error) {
	values, exists := r.URL.Query()[name]
	if !exists {
		return "", hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", nil, []any{name})})
	}
	if len(values) != 1 {
		return "", hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", json.RawMessage(`[]`), []any{name})})
	}
	return values[0], nil
}

// placeSearch 固定 localized 模式；r 的 name 不会改变查询来源或权限，原和中文接口共用相同地点 DTO。
func (s *Server) placeSearch(localized bool) endpoint {
	return func(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
		name, e := queryGeodataString(r, "name")
		if e != nil {
			return e
		}
		rows, e := s.geodata.Places(r.Context(), name, localized)
		if e != nil {
			return e
		}
		writeJSON(w, 200, rows)
		return nil
	}
}

// mapMarkers 按原 schema 顺序校验 r 的四个布尔值及日期，actor 只由存储的本人/共享范围产生结果。
func (s *Server) mapMarkers(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	values := r.URL.Query()
	query := domain.MapQuery{}
	ratings, err := parseRatingsQuery(r)
	if err != nil || (actor.SharedLink != nil && len(ratings) > 0) {
		return invalidBody()
	}
	query.Ratings = ratings
	issues := []domain.ValidationIssue{}
	for _, key := range []string{"isArchived", "isFavorite", "fileCreatedAfter", "fileCreatedBefore", "withPartners", "withSharedAlbums"} {
		entries, exists := values[key]
		if !exists {
			continue
		}
		isDate := strings.HasPrefix(key, "fileCreated")
		if len(entries) != 1 {
			issue := operationTypeIssue("string", json.RawMessage(`[]`), []any{key})
			if isDate {
				issue.Message = "Invalid input: expected ISO 8601 datetime string, received object"
			}
			issues = append(issues, issue)
			continue
		}
		text := entries[0]
		if isDate {
			value, e := parseSearchDate(text)
			if e != nil {
				issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "datetime", Pattern: geodataDatePattern, JSONPath: []any{key}, Message: "Invalid input: expected ISO 8601 datetime string, received string"})
				continue
			}
			if key == "fileCreatedAfter" {
				query.After = &value
			} else {
				query.Before = &value
			}
			continue
		}
		if text != "true" && text != "false" {
			issue := operationEnumIssue([]string{"true", "false"}, []any{key})
			issue.Expected = "stringbool"
			issues = append(issues, issue)
			continue
		}
		flag := text == "true"
		switch key {
		case "isArchived":
			query.Archived = flag
		case "isFavorite":
			query.Favorite = &flag
		case "withPartners":
			query.WithPartners = flag
		case "withSharedAlbums":
			query.WithSharedAlbums = flag
		}
	}
	if e := hlsValidation(issues); e != nil {
		return e
	}
	rows, e := s.geodata.Markers(r.Context(), actor, query)
	if e != nil {
		return e
	}
	writeJSON(w, 200, rows)
	return nil
}

// geodataCoordinate 保留原 Number 转换及 latitude/longitude 闭区间；缺失/非数字为 NaN，重复值按 JS 数组转字符串。
func geodataCoordinate(r *http.Request, key string, minimum, maximum float64) (float64, []domain.ValidationIssue) {
	entries, exists := r.URL.Query()[key]
	value := math.NaN()
	var e error
	if exists {
		text := strings.Join(entries, ",")
		if text == "Infinity" || text == "+Infinity" {
			value = math.Inf(1)
		} else if text == "-Infinity" {
			value = math.Inf(-1)
		} else {
			value, e = timelineNumber(text)
			if e != nil {
				value = math.NaN()
			}
		}
	}
	issue := domain.ValidationIssue{JSONPath: []any{key}}
	yes := true
	switch {
	case math.IsNaN(value):
		issue.Code = "invalid_type"
		issue.Expected = "number"
		issue.Received = "NaN"
		issue.Message = "Invalid input: expected number, received NaN"
	case math.IsInf(value, 0):
		issue.Code = "invalid_type"
		issue.Expected = "number"
		issue.Received = "Infinity"
		issue.Message = "Invalid input: expected number, received number"
	case value < minimum:
		issue.Code = "too_small"
		issue.Origin = "number"
		issue.Minimum = &minimum
		issue.Inclusive = &yes
		issue.Message = "Too small: expected number to be >=" + strconv.FormatFloat(minimum, 'f', -1, 64)
	case value > maximum:
		issue.Code = "too_big"
		issue.Origin = "number"
		issue.Maximum = &maximum
		issue.Inclusive = &yes
		issue.Message = "Too big: expected number to be <=" + strconv.FormatFloat(maximum, 'f', -1, 64)
	default:
		return value, nil
	}
	return value, []domain.ValidationIssue{issue}
}

// reverseGeocode 校验 r 的坐标后调用真实数据库与公开国家资源，actor 已通过地图搜索权限。
func (s *Server) reverseGeocode(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	latitude, issues := geodataCoordinate(r, "lat", -90, 90)
	longitude, more := geodataCoordinate(r, "lon", -180, 180)
	issues = append(issues, more...)
	if e := hlsValidation(issues); e != nil {
		return e
	}
	rows, e := s.geodata.Reverse(r.Context(), latitude, longitude)
	if e != nil {
		return e
	}
	writeJSON(w, 200, rows)
	return nil
}
