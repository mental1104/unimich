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
		Candidates bool   `json:"candidates"`
		Cursor     string `json:"unifiedCursor"`
		Retry      bool   `json:"retrySemantic"`
	}
	if json.Unmarshal(raw, &continuation) != nil {
		return invalidBody()
	}
	q, e := parseSmartRequest(raw, false)
	if e != nil {
		return e
	}
	q.Candidates = continuation.Candidates
	unknown, known := semanticNames(q)
	if q.Candidates && len(known) == 0 {
		return invalidBody()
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
		Unindexed      []string             `json:"unindexed"`
		Concepts       []string             `json:"concepts"`
		Candidates     bool                 `json:"candidates"`
		Albums         searchBucketResponse `json:"albums"`
		Assets         searchAssetsResponse `json:"assets"`
		Phase          string               `json:"phase"`
		SemanticStatus string               `json:"semanticStatus"`
	}{Unindexed: unknown, Concepts: known, Candidates: q.Candidates, Albums: searchBucketResponse{Items: []any{}, Facets: []string{}}, Assets: searchAssetsResponse{searchBucketResponse: searchBucketResponse{Total: len(items), Count: len(items), Items: items, Facets: []string{}}, NextCursor: result.NextCursor}, Phase: result.Phase, SemanticStatus: result.SemanticStatus})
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

func semanticNames(q domain.SmartSearchRequest) ([]string, []string) {
	missing, known := []string{}, []string{}
	if q.Query != nil {
		for _, term := range domain.SemanticTerms(*q.Query) {
			if term.Concept.ID == "" {
				missing = append(missing, term.Text)
			} else {
				known = append(known, term.Concept.ZH)
			}
		}
	}
	return missing, known
}
func (s *Server) semanticControl(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var input struct {
		Paused *bool `json:"paused"`
	}
	if r.Method == "PUT" && (decode(r, &input) != nil || input.Paused == nil) {
		return invalidBody()
	}
	p, e := s.smartSearch.SemanticStatus(r.Context(), input.Paused)
	if e != nil {
		return e
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, p)
	return nil
}
func (s *Server) semanticFeedback(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var input struct{ AssetID, Term, Action string }
	if decode(r, &input) != nil || !collectionID.MatchString(input.AssetID) || !oneOf(input.Action, "confirm", "exclude", "reset") {
		return invalidBody()
	}
	var value *bool
	if input.Action != "reset" {
		v := input.Action == "confirm"
		value = &v
	}
	if e := s.smartSearch.SemanticFeedback(r.Context(), actor, input.AssetID, input.Term, value); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}
