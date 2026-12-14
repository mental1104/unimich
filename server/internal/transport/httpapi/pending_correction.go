package httpapi

import (
	"encoding/hex"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
	"strings"
)

func (s *Server) correctPending(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "no-store")
	id, err := albumID(r)
	if err != nil {
		return err
	}
	var command domain.PendingCorrection
	if err = decode(r, &command); err != nil {
		return err
	}
	if !collectionID.MatchString(command.AssetID) || (command.Action != "directory" && command.Action != "prefix") {
		return invalidBody()
	}
	if command.Confirm != "" {
		if _, err = hex.DecodeString(command.Confirm); err != nil || len(command.Confirm) != 64 {
			return invalidBody()
		}
	}
	id = strings.ToLower(id)
	command.AssetID = strings.ToLower(command.AssetID)
	plan, err := s.presets.CorrectPending(r.Context(), actor, id, command)
	if err != nil {
		return err
	}
	writeJSON(w, 200, plan)
	return nil
}
