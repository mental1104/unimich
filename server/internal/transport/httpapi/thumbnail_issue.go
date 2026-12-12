package httpapi

import (
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
)

func (s *Server) thumbnailIssues(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	after := r.URL.Query().Get("after")
	if after != "" && !validID(after) {
		return invalidBody()
	}
	rows, err := s.manualJobs.ThumbnailIssues(r.Context(), after, nil, r.URL.Query().Get("scope") == "ingest")
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, rows)
	return nil
}
func (s *Server) retryThumbnails(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	for _, id := range body.IDs {
		if !validID(id) {
			return invalidBody()
		}
	}
	count, err := s.manualJobs.RetryThumbnails(r.Context(), body.IDs)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int{"accepted": count})
	return nil
}
