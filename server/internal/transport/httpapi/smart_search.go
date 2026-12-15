package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"net/http"
)

// smartSearchHTTP 校验原两个 DTO 后执行完整 Go 用例；未知内部错误保留原方法级消息，不泄漏模型服务输入。
func (s *Server) smartSearchHTTP(w http.ResponseWriter, r *http.Request, actor domain.Actor, fork bool) error {
	var raw []byte
	var e error
	if r.Body != nil {
		raw, e = io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
		if e != nil {
			return e
		}
	}
	if len(raw) > 10*1024*1024 {
		return &domain.Fault{Kind: domain.TooLarge, Message: "request entity too large"}
	}
	query, e := parseSmartRequest(json.RawMessage(raw), fork)
	if e != nil {
		return e
	}
	if missing, _ := semanticNames(query); len(missing) > 0 {
		w.Header().Set("X-Unimich-Semantic-Index", "partial-or-unavailable")
	}
	result, e := s.smartSearch.Search(r.Context(), actor, query)
	if e != nil {
		return futoIntegrationError(e, "Failed to search smart")
	}
	items := make([]any, 0, len(result.Page.Items))
	for _, row := range result.Page.Items {
		items = append(items, searchItemDTO(row, actor))
	}
	writeJSON(w, 200, struct {
		Albums searchBucketResponse `json:"albums"`
		Assets searchAssetsResponse `json:"assets"`
	}{Albums: searchBucketResponse{Items: []any{}, Facets: []string{}}, Assets: searchAssetsResponse{searchBucketResponse: searchBucketResponse{Total: len(items), Count: len(items), Items: items, Facets: []string{}}, NextPage: result.NextPage, NextCursor: result.NextCursor}})
	return nil
}

// searchSmart 保留官方路径、普通 asset.read 门禁及原分页，不添加 Fork 缓存控制头。
func (s *Server) searchSmart(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.smartSearchHTTP(w, r, actor, false)
}

// searchForkSmart 保留独立 Fork 不缓存头及绑定请求的续页协议，不能作为访问授权令牌。
func (s *Server) searchForkSmart(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "no-store")
	return s.smartSearchHTTP(w, r, actor, true)
}
