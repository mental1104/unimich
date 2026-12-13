package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
)

func (s *Server) browseSnapshot(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	scope := chi.URLParam(r, "scope")
	// 丢弃旧页面在浏览器切换账号后迟到的读写。
	if actor.User.ID == "" || r.URL.Query().Get("userId") != actor.User.ID {
		return invalidBody()
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method == http.MethodGet {
		value, err := s.identity.BrowseSnapshot(r.Context(), actor, scope)
		if err != nil {
			return err
		}
		writeJSON(w, 200, value)
		return nil
	}
	var patch map[string]string
	if err := decode(r, &patch); err != nil {
		return err
	}
	if err := s.identity.SaveBrowseSnapshot(r.Context(), actor, scope, patch, r.URL.Query().Get("initial") == "true"); err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}
