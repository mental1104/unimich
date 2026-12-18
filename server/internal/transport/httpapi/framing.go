package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

func (s *Server) framingRoutes(r chi.Router) {
	if s.framing == nil {
		return
	}
	const path = "/api/fork/framing"
	s.researchRoutes(r)
	s.route(r, "GET", "/api/admin/fork/video-speech", "queue.read", true, s.videoSpeech)
	s.route(r, "GET", "/api/admin/fork/photography-progress", "queue.read", true, s.photographyProgress)
	s.route(r, "GET", path+"/subjects", "asset.read", false, s.photoReviews)
	s.route(r, "GET", path+"/subjects/{id}", "asset.read", false, s.photoReview)
	s.route(r, "PUT", path+"/subjects/{id}", "asset.update", false, s.photoReview)
	s.route(r, "GET", path, "asset.read", false, s.framingList)
	s.route(r, "POST", path+"/batch", "asset.read", false, s.framingBatch)
	s.route(r, "GET", path+"/{id}", "asset.read", false, s.framingPhoto)
	s.route(r, "PUT", path+"/{id}", "asset.update", false, s.framingPhoto)
}

func (s *Server) framingList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	params := r.URL.Query()
	q := ports.FramingQuery{Topic: params.Get("topic"), Mode: params.Get("mode"), Limit: 48}
	if q.Mode == "" {
		q.Mode = "featured"
	}
	for k, v := range map[string]*int{"offset": &q.Offset, "limit": &q.Limit} {
		if params.Has(k) {
			n, err := strconv.Atoi(params.Get(k))
			if err != nil {
				return invalidBody()
			}
			*v = n
		}
	}
	page, err := s.framing.List(r.Context(), actor, q)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

func (s *Server) framingBatch(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	var input struct {
		IDs []string `json:"ids"`
	}
	if err := decode(r, &input); err != nil {
		return err
	}
	items, err := s.framing.Batch(r.Context(), actor, input.IDs)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
	return nil
}

func framingInput(r *http.Request) (*ports.FramingCorrection, error) {
	var body map[string]json.RawMessage
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	c := &ports.FramingCorrection{}
	if json.Unmarshal(body["topic"], &c.Topic) != nil {
		return nil, invalidBody()
	}
	for k, v := range map[string]*string{"label": &c.Label, "version": &c.Version} {
		if raw, ok := body[k]; ok && (json.Unmarshal(raw, v) != nil || *v == "") {
			return nil, invalidBody()
		}
	}
	if raw, ok := body["manual"]; ok {
		c.ManualSet = true
		if string(raw) != "null" {
			var p map[string]*float64
			if json.Unmarshal(raw, &p) != nil || len(p) != 2 || p["x"] == nil || p["y"] == nil {
				return nil, invalidBody()
			}
			c.Manual = &ports.FramingPoint{X: *p["x"], Y: *p["y"]}
		}
	}
	return c, nil
}

func (s *Server) framingPhoto(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	var c *ports.FramingCorrection
	if r.Method == http.MethodPut {
		// PUT 同时返回分析数据，更新权限不能替代读取权限。
		if err := s.identity.Authorize(actor, "asset.read", false); err != nil {
			return err
		}
		var err error
		c, err = framingInput(r)
		if err != nil {
			return err
		}
	}
	entry, err := s.framing.Photo(r.Context(), actor, chi.URLParam(r, "id"), c)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, entry)
	return nil
}

func (s *Server) photographyProgress(w http.ResponseWriter, r *http.Request, _ domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, s.framing.PhotographyProgress(r.Context()))
	return nil
}
