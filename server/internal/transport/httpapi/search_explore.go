package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

func (s *Server) exploreRoutes(r chi.Router) {
	s.route(r, "POST", "/api/fork/search/aggregate", "asset.statistics", false, s.searchAggregate)
	s.route(r, "POST", "/api/fork/search/explore", "asset.read", false, s.searchForkExplore)
}

// 探索只接受固定专题。封面、普通翻页和构图排序的请求互斥，不能透传相簿、用户或其他筛选条件。
func exploreInput(r *http.Request) (*domain.ExploreQuery, error) {
	var input map[string]json.RawMessage
	if err := decode(r, &input); err != nil {
		return nil, err
	}
	var seed *uint32
	q := &domain.ExploreQuery{}
	if json.Unmarshal(input["seed"], &seed) != nil || seed == nil || json.Unmarshal(input["mode"], &q.Mode) != nil {
		return nil, invalidBody()
	}
	q.Seed = *seed
	switch q.Mode {
	case "stories":
		if raw, ok := input["anchor"]; ok {
			if json.Unmarshal(raw, &q.Anchor) != nil || !collectionID.MatchString(q.Anchor) {
				return nil, invalidBody()
			}
			q.Anchor = strings.ToLower(q.Anchor)
			delete(input, "anchor")
		}
		if len(input) != 2 {
			return nil, invalidBody()
		}
	case "covers", "topics":
		if len(input) != 2 {
			return nil, invalidBody()
		}
	case "ids":
		if len(input) != 3 || json.Unmarshal(input["theme"], &q.Theme) != nil || q.Theme != "portrait" {
			return nil, invalidBody()
		}
	case "page":
		if json.Unmarshal(input["theme"], &q.Theme) != nil ||
			!validExploreTheme(q.Theme, "all", "night", "portrait", "mountains", "snow", "water", "plants", "animals", "architecture", "food") {
			return nil, invalidBody()
		}
		delete(input, "mode")
		delete(input, "theme")
		delete(input, "seed")
		for name, raw := range input {
			var id string
			if json.Unmarshal(raw, &id) != nil || !collectionID.MatchString(id) {
				return nil, invalidBody()
			}
			switch name {
			case "anchor":
				q.Anchor = strings.ToLower(id)
			case "after":
				q.After = strings.ToLower(id)
			default:
				return nil, invalidBody()
			}
		}
	default:
		return nil, invalidBody()
	}
	return q, nil
}

func validExploreTheme(theme string, legacy ...string) bool {
	_, ok := domain.SemanticTopic(theme)
	return ok || oneOf(theme, legacy...)
}

func (s *Server) searchForkExplore(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	q, err := exploreInput(r)
	if err != nil {
		return err
	}
	q.Personalize = q.Mode == "stories" && actor.Session != nil && actor.Key == nil && actor.SharedLink == nil
	_, semantic := domain.SemanticTopic(q.Theme)
	if actor.SharedLink == nil && q.Theme != "all" && q.Mode != "stories" && q.Mode != "topics" && !semantic {
		if s.smartSearch != nil {
			q.Model, q.Vectors, err = s.smartSearch.ExploreVectors(r.Context())
		}
		if err != nil || len(q.Vectors) == 0 {
			if r.Context().Err() != nil {
				return r.Context().Err()
			}
			// 不能在翻页或排序时静默切回旧样本。首页仍能独立展示全部照片。
			if q.Mode != "covers" {
				return &domain.Fault{Kind: domain.Unavailable, Message: "Explore themes unavailable"}
			}
			q.Theme = "all"
		}
	}
	page, total, err := s.search.Collection(r.Context(), actor, domain.CollectionSearch{Explore: q})
	if err != nil {
		return err
	}
	switch q.Mode {
	case "stories":
		if page.ExploreStories == nil {
			page.ExploreStories = []domain.ExploreStory{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"stories": page.ExploreStories})
	case "covers", "topics":
		themes := make(map[string]domain.ExploreTheme, len(page.ExploreThemes))
		for name, theme := range page.ExploreThemes {
			if theme.IDs == nil {
				theme.IDs = []string{}
			}
			themes[name] = theme
		}
		writeJSON(w, http.StatusOK, map[string]any{"themes": themes, "themesUnavailable": q.Theme == "all"})
	case "ids":
		ids := page.ExploreIDs
		if ids == nil {
			ids = []string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ids": ids, "total": total})
	case "page":
		items := make([]any, 0, len(page.Items))
		for _, row := range page.Items {
			items = append(items, searchItemDTO(row, actor))
		}
		response := map[string]any{"items": items, "total": total, "hasNext": page.HasNext}
		if page.HasNext && page.ExploreNext != "" {
			response["next"] = page.ExploreNext
		}
		writeJSON(w, http.StatusOK, response)
	}
	return nil
}
