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
		s.route(r, method, "/api/fork/nikon/he-v1.wasm", "asset.view", false, s.serveNikonDecoder)
	}
}

// serveNikonDecoder 只接受登录会话，不向分享链接、API Key 或维护身份开放。
func (s *Server) serveNikonDecoder(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if actor.Session == nil || actor.SharedLink != nil || actor.Key != nil {
		return &domain.Fault{Kind: domain.Forbidden, Message: "Forbidden"}
	}
	module, err := s.nikonDecoder.OpenNikonDecoder(r.Context())
	if errors.Is(err, ports.ErrNotFound) {
		return &domain.Fault{Kind: domain.Missing, Message: "Nikon HE decoder unavailable"}
	}
	if err != nil {
		return err
	}
	defer module.Close()
	w.Header().Set("Content-Type", "application/wasm")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "he-v1.wasm", time.Time{}, module)
	return nil
}
