package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

func (s *Server) photoReviews(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return invalidBody()
	}
	q := ports.ReviewQuery{Filter: "all", Limit: 36}
	for key, v := range params {
		if len(v) != 1 {
			return invalidBody()
		}
		switch key {
		case "filter":
			q.Filter = v[0]
		case "offset":
			q.Offset, err = strconv.Atoi(v[0])
		case "limit":
			q.Limit, err = strconv.Atoi(v[0])
		default:
			return invalidBody()
		}
		if err != nil {
			return invalidBody()
		}
	}
	page, err := s.framing.Reviews(r.Context(), actor, q)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

func reviewInput(r *http.Request) (*ports.ReviewCorrection, error) {
	var body map[string]json.RawMessage
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	c := &ports.ReviewCorrection{}
	raw, present := body["choice"]
	if !present || len(body) != 2 || json.Unmarshal(body["version"], &c.Version) != nil {
		return nil, invalidBody()
	}
	if string(raw) == "null" {
		return c, nil
	}
	var keys map[string]json.RawMessage
	var points []map[string]*float64
	choice := &ports.ReviewChoice{}
	if len(raw) > 4096 || json.Unmarshal(raw, &keys) != nil || len(keys) != 2 || json.Unmarshal(keys["role"], &choice.Role) != nil ||
		json.Unmarshal(keys["points"], &points) != nil || points == nil || len(points) > 8 {
		return nil, invalidBody()
	}
	choice.Points = make([]ports.FramingPoint, len(points))
	for i, p := range points {
		if len(p) != 2 || p["x"] == nil || p["y"] == nil {
			return nil, invalidBody()
		}
		choice.Points[i] = ports.FramingPoint{X: *p["x"], Y: *p["y"]}
	}
	c.Choice = choice
	return c, nil
}

func (s *Server) photoReview(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	var c *ports.ReviewCorrection
	if r.Method == http.MethodPut {
		if err := s.identity.Authorize(actor, "asset.read", false); err != nil {
			return err
		}
		var err error
		c, err = reviewInput(r)
		if err != nil {
			return err
		}
	}
	entry, err := s.framing.Review(r.Context(), actor, chi.URLParam(r, "id"), c)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, entry)
	return nil
}
