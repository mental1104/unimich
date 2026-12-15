package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"net/http"
)

func (s *Server) researchRoutes(r chi.Router) {
	for _, path := range []string{"gear", "candidates", "report"} {
		s.route(r, "GET", "/api/fork/photography/"+path, "asset.read", false, func(w http.ResponseWriter, r *http.Request, a domain.Actor) error {
			w.Header().Set("Cache-Control", "private, no-store")
			var data any
			var err error
			switch path {
			case "gear":
				data, err = s.framing.Gear(r.Context(), a)
			case "candidates":
				data, err = s.framing.DiscoverGear(r.Context(), a)
			case "report":
				result, e := s.framing.Report(r.Context(), a)
				if e != nil {
					return e
				}
				if result == nil {
					writeJSON(w, 202, map[string]bool{"pending": true})
					return nil
				}
				data = result
			}
			if err != nil {
				return err
			}
			writeJSON(w, 200, data)
			return nil
		})
	}
	s.route(r, "PUT", "/api/fork/photography/gear", "userPreference.update", false, func(w http.ResponseWriter, r *http.Request, a domain.Actor) error {
		if err := s.identity.Authorize(a, "asset.read", false); err != nil {
			return err
		}
		var gear ports.Gear
		if err := decode(r, &gear); err != nil {
			return err
		}
		saved, err := s.framing.Register(r.Context(), a, gear)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, 200, saved)
		return nil
	})
	s.route(r, "GET", "/api/fork/photography/fields", "asset.read", false, func(w http.ResponseWriter, r *http.Request, a domain.Actor) error {
		if a.SharedLink != nil {
			return &domain.Fault{Kind: domain.Forbidden, Message: "Owner required"}
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, 200, s.framing.ResearchFields())
		return nil
	})
	s.route(r, "POST", "/api/fork/photography/query", "asset.read", false, s.researchQuery)
	s.route(r, "GET", "/api/fork/photography/scenes/{id}", "asset.read", false, s.researchScene)
	s.route(r, "PUT", "/api/fork/photography/preference", "asset.update", false, s.researchPreference)
}
func (s *Server) researchQuery(w http.ResponseWriter, r *http.Request, a domain.Actor) error {
	// 拍摄信息属于 EXIF 读权限。API key 不能借聚合接口绕过它。
	if err := s.identity.Authorize(a, "asset.read", false); err != nil {
		return err
	}
	var q ports.ResearchQuery
	if err := decode(r, &q); err != nil {
		return err
	}
	result, err := s.framing.Research(r.Context(), a, q)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, result)
	return nil
}
func (s *Server) researchPreference(w http.ResponseWriter, r *http.Request, a domain.Actor) error {
	if err := s.identity.Authorize(a, "asset.read", false); err != nil {
		return err
	}
	var p ports.BlindPreference
	if err := decode(r, &p); err != nil {
		return err
	}
	if err := s.framing.Preference(r.Context(), a, p); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
func (s *Server) researchScene(w http.ResponseWriter, r *http.Request, a domain.Actor) error {
	rows, err := s.framing.ResearchScene(r.Context(), a, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, map[string]any{"items": rows})
	return nil
}
