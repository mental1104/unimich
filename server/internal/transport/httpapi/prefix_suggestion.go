package httpapi

import (
	"net/http"

	"github.com/mental1104/immich/server/internal/domain"
)

func (s *Server) suggestPrefixes(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		PresetID string   `json:"presetId"`
		AssetIDs []string `json:"assetIds"`
	}
	if err := decode(r, &input); err != nil {
		return err
	}
	if !collectionID.MatchString(input.PresetID) || len(input.AssetIDs) == 0 || len(input.AssetIDs) > 200 {
		return invalidBody()
	}
	for _, id := range input.AssetIDs {
		if !collectionID.MatchString(id) {
			return invalidBody()
		}
	}
	items, err := s.presets.SuggestPrefixes(r.Context(), actor, input.PresetID, input.AssetIDs)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
	return nil
}
