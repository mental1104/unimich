package application

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// SmartSearch 组合原权限/目录/中文/EXIF/向量分流，不把独立 Fork 分页混入官方单页契约。
// 模型通信与缓存生命周期由装配层持有，数据库排序与 Unicode 规则分别通过固定端口提供。
type SmartSearch struct {
	search               *Search
	vectors              ports.SmartSearchStore
	hybridStore          ports.HybridSearchStore
	assets               *AssetRead
	info                 *ServerInfo
	embeddings           *TextEmbeddings
	unicode              ports.SearchUnicode
	multilingual, hybrid bool
	models               ports.MachineLearningConfiguration
	configMu             sync.Mutex
	modelSettings        domain.MachineLearningEndpoints
	configured           bool
}

// NewSmartSearch 借用既有用例与端口；multilingual/hybrid 来自原环境开关，不从 HTTP 请求读取。
func NewSmartSearch(search *Search, vectors ports.SmartSearchStore, hybridStore ports.HybridSearchStore, assets *AssetRead, info *ServerInfo, embeddings *TextEmbeddings, unicode ports.SearchUnicode, models ports.MachineLearningConfiguration, multilingual, hybrid bool) *SmartSearch {
	return &SmartSearch{search: search, vectors: vectors, hybridStore: hybridStore, assets: assets, info: info, embeddings: embeddings, unicode: unicode, models: models, multilingual: multilingual, hybrid: hybrid}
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

// embedding 在 ctx 下优先编码原文字，否则先核对参考图读取权限再读取原向量；不允许查询绕过照片权限。
func (s *SmartSearch) embedding(ctx context.Context, actor domain.Actor, q domain.SmartSearchRequest, model string) (string, error) {
	if smartTruthy(q.Query) {
		return s.embeddings.EncodeText(ctx, domain.TextEncodingRequest{ModelName: model, Query: *q.Query, Language: q.Language})
	}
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

// hybridPlan 在 ctx 下把原文字计划和同词国家别名绑定；不改变文字编码器接收的 query。
func (s *SmartSearch) hybridPlan(ctx context.Context, text string) (domain.HybridSearchPlan, error) {
	base, e := s.unicode.HybridQuery(ctx, text)
	if e != nil {
		return domain.HybridSearchPlan{}, e
	}
	out := domain.HybridSearchPlan{Query: base.Query, Terms: []domain.HybridSearchTerm{}}
	for _, term := range base.Terms {
		names, e := s.unicode.CountryNames(ctx, term)
		if e != nil {
			return out, e
		}
		out.Terms = append(out.Terms, domain.HybridSearchTerm{Text: term, CountryNames: names})
	}
	return out, nil
}

// Search 在 ctx 下依原顺序读取配置及执行分流；Fork 摘要在 EXIF 改写前计算，每页重新检查权限。
func (s *SmartSearch) Search(ctx context.Context, actor domain.Actor, input domain.SmartSearchRequest) (domain.SmartSearchResult, error) {
	q := input
	config, e := s.info.Configuration(ctx, "admin", false)
	if e != nil {
		return domain.SmartSearchResult{}, e
	}
	if e = s.configureModels(config); e != nil {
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
	multi := s.multilingual && model == "nllb-clip-base-siglip__v1" && enabled
	if !multi && smartTruthy(q.Query) && q.AssetID == nil && actor.SharedLink == nil && len(q.Legacy.AlbumIDs) == 0 && !smartHasField(q.Structured.Filter, "albumIds") {
		ids, e := s.search.store.SearchAlbumText(ctx, actor.User.ID, *q.Query)
		if e != nil {
			return domain.SmartSearchResult{}, e
		}
		if len(ids) > 0 {
			seed := actor.User.ID + ":" + *q.Query
			var result domain.SmartSearchResult
			if q.IsStructured {
				q.Structured.Filter = replaceSmartCondition(q.Structured.Filter, domain.SearchCondition{Field: "albumIds", Operator: "any", Value: domain.SearchValue{Kind: domain.SearchTexts, Texts: ids}}, true)
				result, e = s.structuredPage(ctx, actor, q.Structured, seed)
			} else {
				q.Legacy.AlbumIDs = nil
				q.Legacy.AlbumIDsAny = ids
				q.Legacy.Seed = seed
				if e = s.legacyScope(ctx, actor, q.Legacy); e == nil {
					result.Page, e = s.search.store.SearchMetadata(ctx, actor.User.ID, smartElevated(actor), q.Legacy)
					if result.Page.HasNext {
						next := strconv.FormatInt(q.Legacy.Page+1, 10)
						result.NextPage = &next
					}
				}
			}
			return wrapSmartContinuation(result, fingerprint), e
		}
	}
	if !multi && smartTruthy(q.Query) && q.AssetID == nil && strings.ContainsFunc(*q.Query, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		structured := smartFilter(q)
		terms := []domain.SearchCondition{}
		for _, field := range []domain.SearchField{"description", "originalFileName", "originalPath", "ocr", "city", "state", "country"} {
			operator := domain.SearchOperator("like")
			if field == "ocr" {
				operator = "matches"
			}
			terms = append(terms, domain.SearchCondition{Field: field, Operator: operator, Value: domain.SearchValue{Kind: domain.SearchText, Text: *q.Query}})
		}
		old := structured.Or
		structured.Or = nil
		for _, term := range terms {
			if len(old) == 0 {
				structured.Or = append(structured.Or, domain.SearchBranch{Conditions: []domain.SearchCondition{term}})
			} else {
				for _, branch := range old {
					structured.Or = append(structured.Or, replaceSmartCondition(branch, term, true))
				}
			}
		}
		result, e := s.structuredPage(ctx, actor, structured, actor.User.ID+":"+*q.Query)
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
	embedding, e := s.embedding(ctx, actor, q, model)
	if e != nil {
		return domain.SmartSearchResult{}, e
	}
	var plan domain.HybridSearchPlan
	useHybrid := s.hybrid && smartTruthy(q.Query)
	if useHybrid {
		plan, e = s.hybridPlan(ctx, *q.Query)
		if e != nil {
			return domain.SmartSearchResult{}, e
		}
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
		if useHybrid {
			result.Page, e = s.hybridStore.HybridSearchStructured(ctx, actor.User.ID, scoped, embedding, plan)
		} else {
			result.Page, e = s.vectors.SmartSearchStructured(ctx, actor.User.ID, scoped, embedding)
		}
		result.Page.Offset = scoped.Offset
		result = smartNext(result.Page, scoped, !q.Fork)
	} else {
		if useHybrid {
			result.Page, e = s.hybridStore.HybridSearchLegacy(ctx, actor.User.ID, smartElevated(actor), q.Legacy, embedding, plan)
		} else {
			result.Page, e = s.vectors.SmartSearchLegacy(ctx, actor.User.ID, smartElevated(actor), q.Legacy, embedding)
		}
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

// configureModels 将完整原配置投影为模型服务设置，相同设置保持已有健康状态与时钟，不修改数据库。
func (s *SmartSearch) configureModels(config map[string]any) error {
	var value struct {
		Enabled bool     `json:"enabled"`
		URLs    []string `json:"urls"`
		Checks  struct {
			Enabled           bool `json:"enabled"`
			Interval, Timeout float64
		} `json:"availabilityChecks"`
	}
	raw, e := json.Marshal(configValue(config, "machineLearning"))
	if e != nil {
		return e
	}
	if e = json.Unmarshal(raw, &value); e != nil {
		return e
	}
	settings := domain.MachineLearningEndpoints{Enabled: value.Enabled, URLs: value.URLs, AvailabilityEnabled: value.Checks.Enabled, Interval: time.Duration(value.Checks.Interval) * time.Millisecond, Timeout: time.Duration(value.Checks.Timeout) * time.Millisecond}
	s.configMu.Lock()
	defer s.configMu.Unlock()
	if s.configured && reflect.DeepEqual(s.modelSettings, settings) {
		return nil
	}
	if e = s.models.Configure(settings); e != nil {
		return e
	}
	s.modelSettings = settings
	s.configured = true
	return nil
}

// Refresh 在 ctx 下处理原启动/配置事件；每次搜索也会核对新配置，因此离线通知不会固定住旧模型端点。
func (s *SmartSearch) Refresh(ctx context.Context) error {
	config, e := s.info.Configuration(ctx, "admin", false)
	if e != nil {
		return e
	}
	return s.configureModels(config)
}
