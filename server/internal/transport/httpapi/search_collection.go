package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var collectionID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// searchCollection 仅接受固定查询结构，成员权限在读取资产时重新验证。
func (s *Server) searchCollection(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		Exclusions   json.RawMessage `json:"forkExclusions"`
		CoverRatios  []float64       `json:"coverRatios"`
		Oldest       bool
		ShuffleSeed  *uint32                      `json:"shuffleSeed"`
		AlbumRatings *string                      `json:"albumRatings"`
		Mode         string                       `json:"mode"`
		Cursor       *string                      `json:"cursor"`
		Page         int64                        `json:"page"`
		AlbumIDs     []string                     `json:"albumIds"`
		ExcludedIDs  []string                     `json:"excludedIds"`
		Rules        []map[string]json.RawMessage `json:"rules"`
	}
	if err := decode(r, &input); err != nil {
		return err
	}
	if (input.Oldest && (input.AlbumIDs == nil || input.ShuffleSeed != nil || input.Mode != "")) || (input.ShuffleSeed != nil && input.AlbumIDs == nil) {
		return invalidBody()
	}
	if input.CoverRatios != nil && input.Mode != "themeCovers" {
		return invalidBody()
	}
	if input.Cursor != nil && input.Mode != "suggestions" {
		return invalidBody()
	}
	coverIDs := input.Mode == "coverIds"
	latest := (coverIDs && input.AlbumIDs == nil) || input.Mode == "latestPhotos" || input.Mode == "latestCover" || input.Mode == "latestCovers"
	if coverIDs && !latest {
		if input.Page != 1 || len(input.AlbumIDs) > 8 || input.ShuffleSeed != nil || input.AlbumRatings != nil {
			return invalidBody()
		}
	} else if input.Mode == "themeCovers" {
		if input.Page != 1 || len(input.AlbumIDs) == 0 || len(input.AlbumIDs) > 8 || len(input.CoverRatios) != len(input.AlbumIDs) || input.ShuffleSeed != nil || input.AlbumRatings != nil {
			return invalidBody()
		}
		for _, ratio := range input.CoverRatios {
			if ratio < 0.25 || ratio > 4 {
				return invalidBody()
			}
		}
	} else if latest {
		if input.Page != 1 || input.AlbumIDs != nil || input.Rules != nil || input.ExcludedIDs != nil {
			return invalidBody()
		}
	} else if input.Mode == "suggestions" {
		if input.AlbumIDs != nil || (input.Cursor == nil) != (input.Page == 1) {
			return invalidBody()
		}
		if err := s.identity.Authorize(actor, "album.read", false); err != nil {
			return err
		}
	} else if input.Mode != "" && (input.AlbumIDs != nil || (input.Mode != "page" && input.Mode != "count") || (input.Mode == "count" && input.Page != 1)) {
		return invalidBody()
	}
	if input.Page < 1 || input.Page > 10000000 || len(input.Rules) > 1000 || len(input.AlbumIDs) > 10000 || (input.AlbumIDs != nil && (len(input.AlbumIDs) == 0 || len(input.Rules)+len(input.ExcludedIDs) > 0)) {
		return invalidBody()
	}
	for _, ids := range [][]string{input.AlbumIDs, input.ExcludedIDs} {
		for _, id := range ids {
			if !collectionID.MatchString(id) {
				return invalidBody()
			}
		}
	}
	q := domain.CollectionSearch{Oldest: input.Oldest, CoverRatios: input.CoverRatios, ShuffleSeed: input.ShuffleSeed, Mode: input.Mode, Page: input.Page, AlbumIDs: input.AlbumIDs, ExcludedIDs: input.ExcludedIDs}
	if input.Cursor != nil {
		stamp, id, ok := strings.Cut(*input.Cursor, ",")
		taken, err := time.Parse(time.RFC3339Nano, stamp)
		if !ok || err != nil || !collectionID.MatchString(id) {
			return invalidBody()
		}
		q.SuggestionAfter = &domain.PendingCursor{TakenAt: taken, ID: id}
	}
	if input.AlbumRatings != nil {
		if input.AlbumIDs == nil || actor.SharedLink != nil {
			return invalidBody()
		}
		ratings, err := parseRatings(*input.AlbumRatings)
		if err != nil {
			return err
		}
		q.AlbumRatings = ratings
	}

	if err := parseCollectionRules(&q, input.Rules); err != nil {
		return err
	}
	if input.Exclusions != nil {
		if !latest || actor.SharedLink != nil {
			return invalidBody()
		}
		var err error
		q.Exclusions, err = parseTimelineExclusions(input.Exclusions)
		if err != nil {
			return err
		}
	}
	result, total, e := s.search.Collection(r.Context(), actor, q)
	if e != nil {
		return e
	}
	if coverIDs {
		writeJSON(w, http.StatusOK, result.CoverIDs)
		return nil
	}
	if input.Mode == "themeCovers" {
		writeJSON(w, http.StatusOK, result.ThemeCovers)
		return nil
	}
	if input.Mode == "count" {
		writeJSON(w, http.StatusOK, map[string]int64{"total": total})
		return nil
	}
	if input.Mode == "suggestions" {
		response := map[string]any{
			"items": result.Suggestions, "albums": result.AlbumDays,
			"albumsTruncated": result.AlbumsTruncated, "hasNext": result.HasNext,
		}
		if result.HasNext && len(result.Suggestions) > 0 {
			last := result.Suggestions[len(result.Suggestions)-1]
			response["nextCursor"] = last.FileCreatedAt.UTC().Format(time.RFC3339Nano) + "," + last.ID
		}
		writeJSON(w, http.StatusOK, response)
		return nil
	}
	items := make([]any, 0, len(result.Items))
	for _, row := range result.Items {
		items = append(items, searchItemDTO(row, actor))
	}
	response := map[string]any{"items": items, "hasNext": result.HasNext}
	if input.Mode == "" || latest {
		response["total"] = total
	}
	writeJSON(w, http.StatusOK, response)
	return nil
}

func parseCollectionRules(q *domain.CollectionSearch, rules []map[string]json.RawMessage) error {
	for _, raw := range rules {
		if len(raw) == 0 || raw["query"] != nil || raw["queryAssetId"] != nil {
			return invalidBody()
		}
		if raw["filter"] != nil {
			rule, e := parseStructuredSearch(raw)
			if e != nil {
				return e
			}
			normalizeAlbumDirectory(&rule.Filter)
			for _, branch := range append(rule.Or, rule.Filter) {
				for _, c := range branch.Conditions {
					if c.Field == "albumIds" {
						return invalidBody()
					}
				}
			}
			q.Structured = append(q.Structured, rule)
		} else {
			rule, e := parseLegacyMetadata(raw)
			if e != nil {
				return e
			}
			if len(rule.AlbumIDs) > 0 {
				return invalidBody()
			}
			q.Legacy = append(q.Legacy, rule)
		}
	}

	return nil
}

func parseTimelineExclusions(raw json.RawMessage) (*domain.CollectionSearch, error) {
	var input struct {
		AlbumIDs, ExcludedIDs []string
		Rules                 []map[string]json.RawMessage
	}
	if json.Unmarshal(raw, &input) != nil || len(input.AlbumIDs) > 10000 || len(input.Rules) > 1000 {
		return nil, invalidBody()
	}
	for _, ids := range [][]string{input.AlbumIDs, input.ExcludedIDs} {
		for _, id := range ids {
			if !collectionID.MatchString(id) {
				return nil, invalidBody()
			}
		}
	}
	q := &domain.CollectionSearch{AlbumIDs: input.AlbumIDs, ExcludedIDs: input.ExcludedIDs}
	return q, parseCollectionRules(q, input.Rules)
}
