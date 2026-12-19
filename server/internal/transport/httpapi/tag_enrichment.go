package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

func (s *Server) enrichmentRoutes(r chi.Router) {
	const base = "/api/fork/tag-rules"
	s.route(r, "GET", base, "userPreference.read", false, s.enrichment)
	s.route(r, "GET", base+"/{id}/matches", "userPreference.read", false, s.enrichment)
	s.route(r, "POST", base+"/preview", "userPreference.read", false, s.enrichment)
	s.route(r, "POST", base, "userPreference.update", false, s.enrichment)
	s.route(r, "POST", base+"/{id}/{command}", "userPreference.update", false, s.enrichment)
	s.route(r, "DELETE", base+"/{id}", "userPreference.update", false, s.enrichment)
	s.route(r, "GET", "/api/admin/fork/tag-rules", "queue.read", true, func(w http.ResponseWriter, r *http.Request, _ domain.Actor) error {
		p, e := s.tags.RuleProgress(r.Context())
		if e != nil {
			return e
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, 200, p)
		return nil
	})
}

// 首期仅依赖元数据节点，不允许把富化结果作为条件或使用未授权的关系 ID。
func enrichmentFields(raw json.RawMessage) bool {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || len(obj) == 0 {
		return false
	}
	for key, v := range obj {
		switch key {
		case "anyOf":
			var groups []json.RawMessage
			if json.Unmarshal(v, &groups) != nil || len(groups) == 0 || len(groups) > 64 {
				return false
			}
			for _, g := range groups {
				if !enrichmentFields(g) {
					return false
				}
			}
		case "mediaType", "mediaCategory", "fileName", "directory", "geo", "takenAfter", "takenBefore", "isFavorite", "isPanorama", "rating", "orientation", "resolution", "make", "model", "city", "state", "country", "lensModel", "deviceModels", "pixelSizes", "exifConditions":
		default:
			return false
		}
	}
	return true
}

func (s *Server) enrichment(w http.ResponseWriter, r *http.Request, a domain.Actor) error {
	for _, p := range []string{"tag.read", "asset.read", "asset.view", "asset.statistics"} {
		if err := s.identity.Authorize(a, p, false); err != nil {
			return err
		}
	}
	ctx := r.Context()
	w.Header().Set("Cache-Control", "private, no-store")
	id := chi.URLParam(r, "id")
	if id != "" && !validID(id) {
		return invalidBody()
	}
	if r.Method == "GET" {
		if id == "" {
			v, e := s.tags.Rules(ctx, a)
			if e != nil {
				return e
			}
			writeJSON(w, 200, v)
			return nil
		}
		after := r.URL.Query().Get("after")
		if after != "" && !validID(after) {
			return invalidBody()
		}
		v, e := s.tags.RuleResults(ctx, a, id, after, r.URL.Query().Get("pending") == "true")
		if e != nil {
			return e
		}
		writeJSON(w, 200, v)
		return nil
	}
	if id != "" {
		cmd := chi.URLParam(r, "command")
		if r.Method == "DELETE" {
			cmd = "delete"
		} else if !oneOf(cmd, "pause", "resume", "retry") {
			return invalidBody()
		}
		if err := s.identity.Authorize(a, "tag.asset", false); err != nil {
			rules, e := s.tags.Rules(ctx, a)
			if e != nil {
				return e
			}
			for _, rule := range rules {
				if strings.EqualFold(rule.ID, id) && rule.AutoTag {
					return err
				}
			}
		}
		if e := s.tags.ChangeRule(ctx, a, id, cmd); e != nil {
			return e
		}
		w.WriteHeader(204)
		return nil
	}
	var d domain.TagRuleDraft
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&d) != nil || decoder.Decode(new(any)) != io.EOF {
		return invalidBody()
	}
	d.Name = strings.TrimSpace(d.Name)
	save := !strings.HasSuffix(r.URL.Path, "/preview")
	if d.Name == "" || utf8.RuneCountInString(d.Name) > 100 || !validID(d.TagID) || save && len(d.Preview) != 64 {
		return invalidBody()
	}
	if (d.AutoTag && d.History) || (d.Exclusive && !d.AutoTag) {
		return invalidBody()
	}
	if d.AutoTag {
		if err := s.identity.Authorize(a, "tag.asset", false); err != nil {
			return err
		}
	}
	if _, err := SmartShareFilter(d.Conditions); err != nil || !enrichmentFields(d.Conditions) {
		return invalidBody()
	}
	v, err := s.tags.PreviewRule(ctx, a, d, save)
	if err != nil {
		return err
	}
	writeJSON(w, 200, v)
	return nil
}
