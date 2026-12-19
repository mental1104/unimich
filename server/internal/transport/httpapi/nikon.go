package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

func (s *Server) nikonRoutes(r chi.Router) {
	if s.nikonDecoder == nil {
		return
	}
	for _, method := range []string{"GET", "HEAD"} {
		s.route(r, method, "/api/fork/nikon/he-v1.wasm", "asset.view", false, s.serveNikonFile)
		s.route(r, method, "/api/fork/nikon/recipes-v1.json", "asset.view", false, s.serveNikonFile)
	}
}

// serveNikonFile 只接受登录会话，不向分享链接、API Key 或维护身份开放。
func (s *Server) serveNikonFile(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if actor.Session == nil || actor.SharedLink != nil || actor.Key != nil {
		return &domain.Fault{Kind: domain.Forbidden, Message: "Forbidden"}
	}
	name, content, open := "he-v1.wasm", "application/wasm", s.nikonDecoder.OpenNikonDecoder
	if r.URL.Path == "/api/fork/nikon/recipes-v1.json" {
		name, content, open = "recipes-v1.json", "application/json", s.nikonDecoder.OpenNikonRecipes
	}
	module, err := open(r.Context())
	if errors.Is(err, ports.ErrNotFound) {
		return &domain.Fault{Kind: domain.Missing, Message: "Nikon resource unavailable"}
	}
	if err != nil {
		return err
	}
	defer module.Close()
	w.Header().Set("Content-Type", content)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, time.Time{}, module)
	return nil
}
