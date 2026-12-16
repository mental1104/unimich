package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
)

// exploreAssetResponse 保留已加载 tags，省略原探索未查询的 owner 和 stack；收藏由当前身份映射。
type exploreAssetResponse struct {
	assetResponse
	Owner *userResponse       `json:"owner,omitempty"`
	Stack *assetStackResponse `json:"stack,omitempty"`
}

// exploreItemResponse 保存原字段值与对应真实资产，避免把分组值误作额外资产属性。
type exploreItemResponse struct {
	Value string               `json:"value"`
	Data  exploreAssetResponse `json:"data"`
}

// exploreGroupResponse 保留原两个分组和空 items 数组。
type exploreGroupResponse struct {
	FieldName string                `json:"fieldName"`
	Items     []exploreItemResponse `json:"items"`
}

// searchExplore 为 actor 返回城市和最近上传两组；城市值取 EXIF，创建时间沿用原毫秒 ISO 格式。
func (s *Server) searchExplore(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	groups, e := s.search.Explore(r.Context(), actor)
	if e != nil {
		return faceError(e, "Failed to get explore data")
	}
	out := make([]exploreGroupResponse, 0, len(groups))
	for _, group := range groups {
		g := exploreGroupResponse{FieldName: group.Field, Items: []exploreItemResponse{}}
		for _, row := range group.Assets {
			value := dateTime(row.CreatedAt)
			if group.Field == "exifInfo.city" && row.EXIF != nil && row.EXIF.City != nil {
				value = *row.EXIF.City
			}
			g.Items = append(g.Items, exploreItemResponse{Value: value, Data: exploreAssetResponse{assetResponse: assetDTO(row, actor)}})
		}
		out = append(out, g)
	}
	writeJSON(w, 200, out)
	return nil
}

// citySearchAssetResponse 只省略城市查询未加载的 stack，不改变旧版搜索接口保留 null 的响应约定。
type citySearchAssetResponse struct {
	searchAssetResponse
	Stack *assetStackResponse `json:"stack,omitempty"`
}

// searchCityAssets 保留原 mapAsset 无 auth 的响应投影；该接口的 isFavorite 即使本人也为 false。
func (s *Server) searchCityAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, e := s.search.Cities(r.Context(), actor)
	if e != nil {
		return faceError(e, "Failed to get assets by city")
	}
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, citySearchAssetResponse{searchAssetResponse: searchAssetResponse{assetResponse: assetDTO(row, domain.Actor{})}})
	}
	writeJSON(w, 200, out)
	return nil
}

// searchQueryValue 保留重复参数为数组，缺失为 nil，供原 DTO 的字符串/数组类型错误使用。
func searchQueryValue(r *http.Request, key string) json.RawMessage {
	values, ok := r.URL.Query()[key]
	if !ok {
		return nil
	}
	if len(values) == 1 {
		raw, _ := json.Marshal(values[0])
		return raw
	}
	raw, _ := json.Marshal(values)
	return raw
}

// searchQueryBoolean 解析原大小写敏感 stringbool；缺失采用 false，类型或取值错误返回完整原问题。
func searchQueryBoolean(raw json.RawMessage, key string) (bool, []domain.ValidationIssue) {
	if raw == nil {
		return false, nil
	}
	if queueJSONType(raw) != "string" {
		return false, []domain.ValidationIssue{operationTypeIssue("string", raw, []any{key})}
	}
	var value string
	_ = json.Unmarshal(raw, &value)
	if value != "true" && value != "false" {
		issue := operationEnumIssue([]string{"true", "false"}, []any{key})
		issue.Expected = "stringbool"
		return false, []domain.ValidationIssue{issue}
	}
	return value == "true", nil
}

// searchPeopleByName 在原 person.read scope 下返回真实排名人物；不复用需要已有面孔的列表过滤器。
func (s *Server) searchPeopleByName(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	raw := searchQueryValue(r, "name")
	issues := []domain.ValidationIssue{}
	var name string
	if queueJSONType(raw) != "string" {
		issues = append(issues, operationTypeIssue("string", raw, []any{"name"}))
	} else {
		_ = json.Unmarshal(raw, &name)
	}
	hidden, more := searchQueryBoolean(searchQueryValue(r, "withHidden"), "withHidden")
	issues = append(issues, more...)
	if len(issues) > 0 {
		return hlsValidation(issues)
	}
	people, e := s.people.SearchByName(r.Context(), actor, name, hidden, r.Header.Get("X-Unimich-People-Visibility") == "regular")
	if e != nil {
		return faceError(e, "Failed to search person")
	}
	out := make([]map[string]any, 0, len(people))
	for _, p := range people {
		out = append(out, personDTO(p))
	}
	writeJSON(w, 200, out)
	return nil
}

// searchSuggestions 验证六种原建议类型、可选字符串和 includeNull，保持 schema 顺序聚合问题。
func (s *Server) searchSuggestions(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	q := domain.SearchSuggestion{}
	issues := []domain.ValidationIssue{}
	types := []string{"country", "state", "city", "camera-make", "camera-model", "camera-lens-model"}
	raw := searchQueryValue(r, "type")
	_ = json.Unmarshal(raw, &q.Type)
	valid := false
	for _, kind := range types {
		valid = valid || q.Type == kind
	}
	if !valid {
		issues = append(issues, operationEnumIssue(types, []any{"type"}))
	}
	for _, field := range []struct {
		name   string
		target *string
	}{{"country", &q.Country}, {"state", &q.State}, {"make", &q.Make}, {"model", &q.Model}, {"lensModel", &q.LensModel}} {
		raw := searchQueryValue(r, field.name)
		if raw == nil {
			continue
		}
		if queueJSONType(raw) != "string" {
			issues = append(issues, operationTypeIssue("string", raw, []any{field.name}))
		} else {
			_ = json.Unmarshal(raw, field.target)
		}
	}
	flag, more := searchQueryBoolean(searchQueryValue(r, "includeNull"), "includeNull")
	q.IncludeNull = flag
	issues = append(issues, more...)
	if len(issues) > 0 {
		return hlsValidation(issues)
	}
	values, e := s.search.Suggestions(r.Context(), actor, q)
	if e != nil {
		return faceError(e, "Failed to get search suggestions")
	}
	writeJSON(w, 200, values)
	return nil
}
