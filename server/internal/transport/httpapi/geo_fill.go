package httpapi

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

func (s *Server) geoFillRoutes(r chi.Router) {
	const root = "/api/fork/geo-fill"
	if s.geoFill == nil {
		return
	}
	s.route(r, "GET", root, "asset.read", false, s.geoFillList)
	s.route(r, "GET", root+"/options", "asset.read", false, s.geoFillOptions)
	s.route(r, "GET", root+"/heat", "asset.read", false, s.geoFillHeat)
	s.route(r, "POST", root+"/confirm", "asset.update", false, s.geoFillConfirm)
	s.route(r, "POST", root+"/undo", "asset.update", false, s.geoFillUndo)
	s.route(r, "POST", root+"/embed", "asset.update", false, s.geoFillEmbed)
}

// 共享链接和维护会话不得借用被分享人的照片作为定位依据。
func (s *Server) geoFillAccess(w http.ResponseWriter, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	if actor.User.ID == "" || actor.SharedLink != nil {
		return &domain.Fault{Kind: domain.Forbidden, Message: "Owner required"}
	}
	return s.identity.Authorize(actor, "asset.read", false)
}

func (s *Server) geoFillList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if err := s.geoFillAccess(w, actor); err != nil {
		return err
	}
	params := r.URL.Query()
	q := ports.GeoFillQuery{Mode: params.Get("mode"), Camera: params.Get("camera"), AlbumID: params.Get("albumId"), Cursor: params.Get("cursor")}
	if q.Mode == "" {
		q.Mode = "missing"
	}
	if raw := params.Get("year"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return invalidBody()
		}
		q.Year = n
	}
	if params.Has("from") || params.Has("until") {
		from, e1 := time.Parse(time.RFC3339Nano, params.Get("from"))
		until, e2 := time.Parse(time.RFC3339Nano, params.Get("until"))
		if e1 != nil || e2 != nil || q.Mode != "references" {
			return invalidBody()
		}
		q.From, q.Until = from, until
	}
	page, err := s.geoFill.List(r.Context(), actor, q)
	if err != nil {
		return err
	}
	writeJSON(w, 200, page)
	return nil
}

func (s *Server) geoFillOptions(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if err := s.geoFillAccess(w, actor); err != nil {
		return err
	}
	options, err := s.geoFill.Options(r.Context(), actor)
	if err != nil {
		return err
	}
	writeJSON(w, 200, options)
	return nil
}

func (s *Server) geoFillHeat(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if err := s.geoFillAccess(w, actor); err != nil {
		return err
	}
	var bounds *ports.GeoHeatBounds
	if r.URL.RawQuery != "" {
		params, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(params) != 4 {
			return invalidBody()
		}
		bounds = &ports.GeoHeatBounds{}
		for name, target := range map[string]*float64{"west": &bounds.West, "south": &bounds.South, "east": &bounds.East, "north": &bounds.North} {
			if len(params[name]) != 1 {
				return invalidBody()
			}
			*target, err = strconv.ParseFloat(params.Get(name), 64)
			if err != nil {
				return invalidBody()
			}
		}
	}
	points, err := s.geoFill.Heat(r.Context(), actor, bounds)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string][]ports.GeoHeatPoint{"items": points})
	return nil
}

func (s *Server) geoFillConfirm(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if err := s.geoFillAccess(w, actor); err != nil {
		return err
	}
	var req struct {
		IDs       []string `json:"ids"`
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Latitude == nil || req.Longitude == nil {
		return invalidBody()
	}
	batch, err := s.geoFill.Confirm(r.Context(), actor, req.IDs, *req.Latitude, *req.Longitude)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]string{"batch": batch})
	return nil
}

func (s *Server) geoFillUndo(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if err := s.geoFillAccess(w, actor); err != nil {
		return err
	}
	var req struct {
		IDs   []string `json:"ids"`
		Batch string   `json:"batch"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := s.geoFill.Undo(r.Context(), actor, req.Batch, req.IDs); err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}

func (s *Server) geoFillEmbed(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if err := s.geoFillAccess(w, actor); err != nil {
		return err
	}
	if err := s.identity.Authorize(actor, "asset.upload", false); err != nil {
		return err
	}
	var req struct {
		ID    string `json:"id"`
		Batch string `json:"batch"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if !domain.ValidSceneUUID(req.ID) || !validID(req.Batch) {
		return invalidBody()
	}
	if err := s.photoEditCommitter.EmbedGeoFill(r.Context(), actor, req.ID, req.Batch); err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}
