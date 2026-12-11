package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"net/http"
)

func (s *Server) searchUnified(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "no-store")
	raw, e := io.ReadAll(io.LimitReader(r.Body, 1024*1024+1))
	if e != nil {
		return e
	}
	if len(raw) > 1024*1024 {
		return &domain.Fault{Kind: domain.TooLarge, Message: "request entity too large"}
	}
	var continuation struct {
		Cursor string `json:"unifiedCursor"`
		Retry  bool   `json:"retrySemantic"`
	}
	if json.Unmarshal(raw, &continuation) != nil {
		return invalidBody()
	}
	q, e := parseSmartRequest(raw, false)
	if e != nil {
		return e
	}
	result, e := s.unifiedSearch.Search(r.Context(), actor, q, continuation.Cursor, continuation.Retry)
	if e != nil {
		return futoIntegrationError(e, "Failed to search")
	}
	items := make([]any, 0, len(result.Page.Items))
	for _, row := range result.Page.Items {
		items = append(items, searchItemDTO(row, actor))
	}
	writeJSON(w, 200, struct {
		Albums         searchBucketResponse `json:"albums"`
		Assets         searchAssetsResponse `json:"assets"`
		Phase          string               `json:"phase"`
		SemanticStatus string               `json:"semanticStatus"`
	}{Albums: searchBucketResponse{Items: []any{}, Facets: []string{}}, Assets: searchAssetsResponse{searchBucketResponse: searchBucketResponse{Total: len(items), Count: len(items), Items: items, Facets: []string{}}, NextCursor: result.NextCursor}, Phase: result.Phase, SemanticStatus: result.SemanticStatus})
	return nil
}

func (s *Server) cancelUnifiedSearch(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		Cursor string `json:"unifiedCursor"`
	}
	raw, e := io.ReadAll(io.LimitReader(r.Body, 4097))
	if e != nil {
		return e
	}
	if len(raw) > 4096 || json.Unmarshal(raw, &input) != nil {
		return invalidBody()
	}
	if e = s.unifiedSearch.Cancel(r.Context(), actor, input.Cursor); e != nil {
		return futoIntegrationError(e, "Failed to cancel search")
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
