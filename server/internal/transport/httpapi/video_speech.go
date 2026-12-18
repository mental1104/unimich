package httpapi

import (
	"encoding/json"
	"net/http"
	"os"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/speech"
)

func (s *Server) videoSpeech(w http.ResponseWriter, _ *http.Request, _ domain.Actor) error {
	w.Header().Set("Cache-Control", "no-store")
	var status speech.Status
	data, err := os.ReadFile("/video-speech/status.json")
	if err != nil || json.Unmarshal(data, &status) != nil || status.GeneratedAt.IsZero() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "Speech status unavailable"})
		return nil
	}
	writeJSON(w, http.StatusOK, status)
	return nil
}
