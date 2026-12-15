package application

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SmartSearch 对文字仅访问离线索引，参考图沿用已有向量。
type SmartSearch struct {
	search  *Search
	vectors ports.SmartSearchStore

	assets  *AssetRead
	info    *ServerInfo
	offline ports.SemanticStore
}

func NewSmartSearch(search *Search, vectors ports.SmartSearchStore, assets *AssetRead, info *ServerInfo, offline ports.SemanticStore) *SmartSearch {
	return &SmartSearch{search: search, vectors: vectors, assets: assets, info: info, offline: offline}
}

// smartElevated 只检查当前会话有效 PIN，API Key 不继承用户在其他会话的提权。
func smartElevated(actor domain.Actor) bool {
	return actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
}

// smartTruthy 区分未提供与空文本；官方 DTO 允许空 query，不能把它当作模型输入。
func smartTruthy(text *string) bool { return text != nil && *text != "" }

// smartNext 只根据真实余量设置原分页字段，rankedSingle 保留官方结构化向量不发排名游标的行为。
func smartNext(page domain.SearchPage, q domain.StructuredSearch, rankedSingle bool) domain.SmartSearchResult {
	out := domain.SmartSearchResult{Page: page}
	if !page.HasNext || rankedSingle {
		return out
	}
	if q.Page != nil {
		v := strconv.FormatInt(*q.Page+1, 10)
		out.NextPage = &v
	} else {
		raw, _ := domain.FutoJSON(struct {
			Offset int64 `json:"offset"`
		}{page.Offset + q.Size})
		v := base64.RawURLEncoding.EncodeToString(raw)
		out.NextCursor = &v
	}
	return out
}

// structuredPage 在 ctx 下只执行原 scope/分页，不进行元数据端点额外的目录文字猜测。
func (s *SmartSearch) structuredPage(ctx context.Context, actor domain.Actor, q domain.StructuredSearch, seed string) (domain.SmartSearchResult, error) {
	q, e := s.search.structuredScope(ctx, actor, q)
	if e != nil {
		return domain.SmartSearchResult{}, e
	}
	if q.Page != nil {
		q.Offset = (*q.Page - 1) * q.Size
	} else if q.Cursor != nil {
		q.Offset, e = decodeSearchOffset(*q.Cursor)
		if e != nil {
			return domain.SmartSearchResult{}, e
		}
	}
	q.Seed = seed
	page, e := s.search.store.SearchStructured(ctx, actor.User.ID, q)
	if e != nil {
		return domain.SmartSearchResult{}, e
	}
	page.Offset = q.Offset
	return smartNext(page, q, false), nil
}

// legacyScope 在 ctx 下检查原 visibility 及显式相簿权限，不重复触发目录文字分流。
func (s *SmartSearch) legacyScope(ctx context.Context, actor domain.Actor, q domain.MetadataSearch) error {
	if q.Visibility == "locked" && !smartElevated(actor) {
		return fault(domain.Unauthenticated, "Elevated permission is required")
	}
	for _, id := range append(append([]string{}, q.AlbumIDs...), q.AlbumIDsAny...) {
		ok, e := s.search.canReadSearchAlbum(ctx, actor, id)
		if e != nil {
			return e
		}
		if !ok {
			return fault(domain.Invalid, "Not found or no album.read access")
		}
	}
	return nil
}

// embedding 仅用于已有参考图向量。
func (s *SmartSearch) embedding(ctx context.Context, actor domain.Actor, q domain.SmartSearchRequest) (string, error) {
	if q.AssetID != nil {
		allowed, e := s.assets.allowed(ctx, actor, *q.AssetID)
		if e != nil {
			return "", e
		}
		if !allowed || strings.ToLower(*q.AssetID) != *q.AssetID {
			return "", fault(domain.Invalid, "Not found or no asset.read access")
		}
		value, e := s.vectors.SmartSearchEmbedding(ctx, *q.AssetID)
		if e != nil {
			return "", e
		}
		if value == nil || *value == "" {
			return "", fault(domain.Invalid, "Asset "+*q.AssetID+" has no embedding")
		}
		return *value, nil
	}
	return "", fault(domain.Invalid, "Either `query` or `queryAssetId` must be set")
}

// Search 在 ctx 下依原顺序读取配置及执行分流；Fork 摘要在 EXIF 改写前计算，每页重新检查权限。
func (s *SmartSearch) Search(ctx context.Context, actor domain.Actor, input domain.SmartSearchRequest) (domain.SmartSearchResult, error) {
	q := input
	config, e := s.info.Configuration(ctx, "admin", false)
	if e != nil {
		return domain.SmartSearchResult{}, e
	}

	enabled, _ := configValue(config, "machineLearning", "enabled").(bool)
	clip, _ := configValue(config, "machineLearning", "clip", "enabled").(bool)
	model, _ := configValue(config, "machineLearning", "clip", "modelName").(string)
	enabled = enabled && clip
	fingerprint := ""
	if q.Fork {
		filter, e := domain.MergeFutoJSON(json.RawMessage(`{"trashedAt":{"eq":null}}`), q.FilterJSON)
		if e != nil {
			return domain.SmartSearchResult{}, e
		}
		q.Structured.Filter = replaceSmartCondition(q.Structured.Filter, domain.SearchCondition{Field: "trashedAt", Operator: "eq", Value: domain.SearchValue{Kind: domain.SearchDate, Null: true}}, false)
		raw, e := domain.FutoJSON([]any{actor.User.ID, smartElevated(actor), model, q.Query, q.AssetID, q.Language, filter, q.Structured.Size, q.Structured.WithEXIF})
		if e != nil {
			return domain.SmartSearchResult{}, e
		}
		sum := sha256.Sum256(raw)
		fingerprint = hex.EncodeToString(sum[:])
		offset, e := decodeSmartContinuation(q.Continuation, fingerprint)
		if e != nil {
			return domain.SmartSearchResult{}, e
		}
		if offset > 0 {
			cursor, _ := domain.FutoJSON(struct {
				Offset int64 `json:"offset"`
			}{offset})
			value := base64.RawURLEncoding.EncodeToString(cursor)
			q.Structured.Cursor = &value
		}
	}
	q = applySmartExif(q)

	if smartTruthy(q.Query) {
		if actor.SharedLink != nil {
			return domain.SmartSearchResult{}, fault(domain.Forbidden, "Account required")
		}
		var offset int64
		size := q.Legacy.Size
		if q.IsStructured {
			q.Structured, e = s.search.structuredScope(ctx, actor, q.Structured)
			size = q.Structured.Size
			if e == nil && q.Structured.Cursor != nil {
				offset, e = decodeSearchOffset(*q.Structured.Cursor)
			} else if q.Structured.Page != nil {
				offset = (*q.Structured.Page - 1) * size
			}
		} else {
			e = s.legacyScope(ctx, actor, q.Legacy)
			offset = (max(q.Legacy.Page, 1) - 1) * size
		}
		if e != nil {
			return domain.SmartSearchResult{}, e
		}
		page, _, e := s.offlinePage(ctx, actor, q, "", offset, size)
		result := smartNext(page, q.Structured, false)
		if !q.IsStructured {
			result = domain.SmartSearchResult{Page: page}
			if page.HasNext {
				v := strconv.FormatInt(max(1, q.Legacy.Page)+1, 10)
				result.NextPage = &v
			}
		}
		return wrapSmartContinuation(result, fingerprint), e
	}
	if !smartTruthy(q.Query) && q.AssetID == nil && q.IsStructured {
		result, e := s.structuredPage(ctx, actor, q.Structured, "")
		return wrapSmartContinuation(result, fingerprint), e
	}
	if !q.IsStructured && q.Legacy.Visibility == "locked" && !smartElevated(actor) {
		return domain.SmartSearchResult{}, fault(domain.Unauthenticated, "Elevated permission is required")
	}
	if !enabled {
		return domain.SmartSearchResult{}, fault(domain.Invalid, "Smart search is not enabled")
	}
	var scoped domain.StructuredSearch
	if q.IsStructured {
		scoped, e = s.search.structuredScope(ctx, actor, q.Structured)
	}
	if e != nil {
		return domain.SmartSearchResult{}, e
	}
	embedding, e := s.embedding(ctx, actor, q)
	if e != nil {
		return domain.SmartSearchResult{}, e
	}
	var result domain.SmartSearchResult
	if q.IsStructured {
		scoped.Offset = 0
		if q.Fork && scoped.Cursor != nil {
			scoped.Offset, e = decodeSearchOffset(*scoped.Cursor)
			if e != nil {
				return result, e
			}
		}
		result.Page, e = s.vectors.SmartSearchStructured(ctx, actor.User.ID, scoped, embedding)
		result.Page.Offset = scoped.Offset
		result = smartNext(result.Page, scoped, !q.Fork)
	} else {
		result.Page, e = s.vectors.SmartSearchLegacy(ctx, actor.User.ID, smartElevated(actor), q.Legacy, embedding)
		if result.Page.HasNext {
			next := strconv.FormatInt(q.Legacy.Page+1, 10)
			result.NextPage = &next
		}
	}
	return wrapSmartContinuation(result, fingerprint), e
}

var smartFingerprintPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// decodeSmartContinuation 严格核对原版本/正安全整数/摘要，但沿用 Node Base64 对空白和非字母字符的宽容解码。
func decodeSmartContinuation(cursor *string, fingerprint string) (int64, error) {
	if cursor == nil {
		return 0, nil
	}
	invalid := fault(domain.Invalid, "Invalid smart search continuation")
	var normalized strings.Builder
	for _, r := range *cursor {
		if r == '=' {
			break
		}
		switch {
		case r == '-':
			normalized.WriteByte('+')
		case r == '_':
			normalized.WriteByte('/')
		case r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '/':
			normalized.WriteRune(r)
		}
	}
	value := normalized.String()
	if len(value)%4 == 1 {
		value = value[:len(value)-1]
	}
	raw, e := base64.RawStdEncoding.DecodeString(value)
	if e != nil {
		return 0, invalid
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil || len(body) != 3 {
		return 0, invalid
	}
	var version, offset float64
	var token string
	if json.Unmarshal(body["version"], &version) != nil || version != 1 || json.Unmarshal(body["offset"], &offset) != nil || offset < 1 || offset > 9007199254740991 || math.Trunc(offset) != offset || json.Unmarshal(body["fingerprint"], &token) != nil || !smartFingerprintPattern.MatchString(token) || token != fingerprint {
		return 0, invalid
	}
	return int64(offset), nil
}

// wrapSmartContinuation 只包装真实 nextCursor，不按结果条数猜测下一页；官方调用 fingerprint 为空，原样返回。
func wrapSmartContinuation(result domain.SmartSearchResult, fingerprint string) domain.SmartSearchResult {
	if fingerprint != "" && result.NextCursor != nil {
		offset, e := decodeSearchOffset(*result.NextCursor)
		if e == nil {
			raw, _ := domain.FutoJSON(struct {
				Version     int    `json:"version"`
				Offset      int64  `json:"offset"`
				Fingerprint string `json:"fingerprint"`
			}{1, offset, fingerprint})
			cursor := base64.RawURLEncoding.EncodeToString(raw)
			result.NextCursor = &cursor
		}
	}
	return result
}

func (s *SmartSearch) offlinePage(ctx context.Context, actor domain.Actor, q domain.SmartSearchRequest, after string, offset, size int64) (domain.SearchPage, string, error) {
	page := domain.SearchPage{Offset: offset}
	ids, e := s.offline.SemanticIDs(ctx, actor.User.ID, smartElevated(actor), q, after, offset, size+1, false)
	if e != nil {
		return page, "", e
	}
	if int64(len(ids)) > size {
		page.HasNext = true
		ids = ids[:size]
		after = ids[len(ids)-1]
	}
	page.Items, e = s.offline.UnifiedItems(ctx, actor.User.ID, smartElevated(actor), q, ids, false)
	return page, after, e
}
func (s *SmartSearch) SemanticStatus(ctx context.Context, p *bool) (domain.SemanticProgress, error) {
	return s.offline.SemanticStatus(ctx, p)
}
func (s *SmartSearch) SemanticFeedback(ctx context.Context, actor domain.Actor, id, term string, value *bool) error {
	c, ok := domain.LookupConcept(term)
	if !ok || actor.SharedLink != nil {
		return fault(domain.Invalid, "Unknown concept")
	}
	changed, e := s.offline.SemanticFeedback(ctx, actor.User.ID, id, c.ID, value, smartElevated(actor))
	if e == nil && !changed {
		return fault(domain.Invalid, "Feedback unavailable")
	}
	return e
}
