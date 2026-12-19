package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
	"strings"
	"time"
)

// SmartShareFilter 只编译已保存且重新校验过的规则。未知条件不能静默省略后扩大共享范围。
func SmartShareFilter(raw json.RawMessage) (domain.StructuredSearch, error) {
	return compilePresetFilter(raw, true)
}

func compilePresetFilter(raw json.RawMessage, shared bool) (domain.StructuredSearch, error) {
	var empty domain.StructuredSearch
	normalized, err := presetConditions(raw)
	if err != nil {
		return empty, err
	}
	var fields map[string]any
	if err = json.Unmarshal(normalized, &fields); err != nil {
		return empty, err
	}
	filter := map[string]map[string]any{}
	put := func(field, op string, v any) {
		if filter[field] == nil {
			filter[field] = map[string]any{}
		}
		filter[field][op] = v
	}
	escape := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)
	var or []any
	for field, v := range fields {
		switch field {
		case "anyOf":
			put("forkGroups", "any", v)
		case "geo":
			put("forkGeo", "within", v)
		case "takenAfter", "takenBefore":
			text := v.(string)
			t, err := time.Parse(time.RFC3339, text)
			unit := time.Second
			if len(text) == 10 {
				t, err = time.Parse("2006-01-02", text)
				unit = 24 * time.Hour
			}
			if err != nil {
				return empty, err
			}
			if field == "takenAfter" {
				put("takenAt", "gte", t)
			} else {
				put("takenAt", "lte", t.Add(unit-time.Millisecond))
			}
		case "versionCount":
			put("forkVersionCount", "gt", v)
		case "mediaType":
			put("type", "eq", strings.ToUpper(v.(string)))
		case "isFavorite", "isPanorama", "rating", "orientation", "resolution":
			put(field, "eq", v)
		case "make", "model", "country", "state", "city", "lensModel":
			if v == "" {
				v = nil
			}
			put(field, "eq", v)
		case "deviceModels":
			put("model", "in", v)
		case "personIds", "tagIds":
			if v == nil {
				put("hasTags", "eq", false)
			} else {
				put(field, "any", v)
			}
		case "forkShot", "forkPlacement":
			if shared {
				return empty, invalidBody()
			}
			put(field, "in", v)
		case "pixelSizes":
			put("forkPixelSize", "in", v)
		case "mediaCategory":
			flag := map[string]string{"phone-video": "isPhoneVideo", "screenshot": "isScreenshot", "iphone-screenshot": "forkIphoneScreenshot", "ipad-screenshot": "forkIpadScreenshot", "lightroom-result": "forkLightroomResult", "affinity-result": "forkAffinityResult", "versions-over-three": "forkPhotoVersionsOverThree", "delta-screenshot": "isDeltaScreenshot", "steam-screenshot": "isSteamScreenshot", "switch-screenshot": "isSwitchScreenshot", "3ds-screenshot": "isNintendo3dsScreenshot"}[v.(string)]
			if flag == "" {
				return empty, invalidBody()
			}
			put(flag, "eq", true)
		case "exifConditions":
			for _, item := range v.([]any) {
				c := item.(map[string]any)
				put(c["field"].(string), c["operator"].(string), c["value"])
			}
		case "fileName":
			rule := v.(map[string]any)
			op := rule["operator"].(string)
			if op == "contains" {
				op = "like"
			}
			for _, name := range rule["values"].([]any) {
				or = append(or, map[string]any{"originalFileName": map[string]any{op: escape.Replace(name.(string))}})
			}
		case "directory":
			rule := v.(map[string]any)
			prefix := strings.TrimRight(rule["path"].(string), "/") + "/"
			if strings.HasPrefix(prefix, "/**/") && len(prefix) > 4 {
				prefix = "%" + escape.Replace(prefix[3:])
			} else {
				prefix = escape.Replace(prefix)
			}
			put("originalPath", "startsWith", prefix)
			if !rule["recursive"].(bool) {
				put("originalPath", "notLike", prefix+"%/%")
			}
		default:
			// 排名搜索、归档和依赖相簿成员本身的条件不能作为自动授权依据。
			return empty, &domain.Fault{Kind: domain.Invalid, Message: "Unsupported automatic sharing condition"}
		}
	}
	if len(filter) == 0 && len(or) == 0 {
		return empty, invalidBody()
	}
	if shared {
		put("visibility", "eq", "timeline")
	}
	obj := map[string]any{}
	for k, v := range filter {
		obj[k] = v
	}
	if len(or) > 0 {
		obj["or"] = or
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return empty, err
	}
	return parseStructuredSearch(map[string]json.RawMessage{"filter": encoded})
}

func (s *Server) presetShare(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := albumID(r)
	if e != nil {
		return e
	}
	album, e := s.presets.Share(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, map[string]string{"albumId": album})
	return nil
}

func (s *Server) presetDelta(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := albumID(r)
	if e != nil {
		return e
	}
	var body struct {
		AlbumID  string `json:"albumId" required:"true"`
		Revision string `json:"revision"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	if !validID(body.AlbumID) || (body.Revision != "" && len(body.Revision) != 64) {
		return invalidBody()
	}
	result, e := s.presets.ShareDelta(r.Context(), actor, id, body.AlbumID, body.Revision)
	if e != nil {
		return e
	}
	writeJSON(w, 200, result)
	return nil
}
