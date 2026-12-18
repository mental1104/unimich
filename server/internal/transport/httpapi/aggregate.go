package httpapi

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/mental1104/immich/server/internal/domain"
)

func (s *Server) searchAggregate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if err := s.identity.Authorize(actor, "asset.read", false); err != nil {
		return err
	}
	var q *domain.AggregateQuery
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || q == nil || d.Decode(new(any)) != io.EOF {
		return invalidBody()
	}
	result, err := s.search.Aggregate(r.Context(), actor, *q)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, result)
	return nil
}
