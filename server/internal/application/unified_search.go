package application

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
	randv2 "math/rand/v2"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

type unifiedCursor struct {
	Session string `json:"s"`
	Phase   string `json:"p"`
	Rank    int    `json:"r,omitempty"`
	After   string `json:"a,omitempty"`
	Offset  int64  `json:"o,omitempty"`
}

// UnifiedSearch 只在本进程保留有界待办ID；会话、锁和智能结果都由Valkey的TTL管理。
// 后台一次只扩展一批近邻候选，List去重追加，前台每页最多取101个ID。
type UnifiedSearch struct {
	smart        *SmartSearch
	store        ports.UnifiedSearchStore
	cache        ports.UnifiedSearchCache
	encode       func(context.Context, domain.SmartSearchRequest) (string, bool, error)
	ctx          context.Context
	cancel       context.CancelFunc
	queue        chan unifiedWork
	shuffleQueue chan unifiedWork
	wg           sync.WaitGroup
}

func NewUnifiedSearch(parent context.Context, smart *SmartSearch, store ports.UnifiedSearchStore, cache ports.UnifiedSearchCache) *UnifiedSearch {
	ctx, cancel := context.WithCancel(parent)
	s := &UnifiedSearch{smart: smart, store: store, cache: cache, encode: smart.unifiedEmbedding, ctx: ctx, cancel: cancel, queue: make(chan unifiedWork, 16), shuffleQueue: make(chan unifiedWork, 16)}
	// 全局洗牌需要读完整个候选集，单独限为一个工作者，避免阻塞常规搜索。
	s.wg.Add(2)
	go s.work(s.queue)
	go s.work(s.shuffleQueue)
	return s
}
func (s *UnifiedSearch) Close() { s.cancel(); s.wg.Wait() }

type unifiedWork struct {
	id         string
	candidates int64
}

func (s *UnifiedSearch) schedule(j *domain.UnifiedSession) {
	queue := s.queue
	if shuffleSeed(j.Query) != nil {
		queue = s.shuffleQueue
	}
	select {
	case queue <- unifiedWork{j.ID, j.Candidates}:
	default:
	}
}
func (s *UnifiedSearch) work(queue <-chan unifiedWork) {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case id := <-queue:
			s.prepare(id.id, id.candidates)
		}
	}
}
func (s *UnifiedSearch) prepare(id string, expected int64) {
	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Minute)
	defer cancel()
	j, e := s.cache.Load(ctx, id)
	if e != nil || j == nil || (j.Status != "pending" && j.Status != "ready") || j.Complete || j.Candidates != expected {
		return
	}
	lease := domain.NewFutoUUID()
	claimed, e := s.cache.Claim(ctx, id, lease, expected)
	if e != nil || !claimed {
		return
	}
	heartbeatDone := make(chan struct{})
	heartbeatStopped := make(chan struct{})
	go func() {
		defer close(heartbeatStopped)
		timer := time.NewTicker(10 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-heartbeatDone:
				return
			case <-timer.C:
				ok, err := s.cache.Renew(ctx, id, lease)
				if err != nil || !ok {
					cancel()
					return
				}
			}
		}
	}()
	defer func() { close(heartbeatDone); <-heartbeatStopped }()
	embedding, enabled, e := s.encode(ctx, j.Query)
	status := "ready"
	if seed := shuffleSeed(j.Query); seed != nil && e == nil {
		e = s.prepareShuffle(ctx, j, lease, *seed, embedding, enabled)
	} else if !enabled && e == nil {
		status = "disabled"
	} else if e == nil {
		limit := j.Candidates * 2
		if limit == 0 {
			limit = 512
		}
		if limit > 1100001 {
			limit = 1100001
		}
		var batch domain.UnifiedCandidates
		batch, e = s.store.UnifiedCandidates(ctx, j.Owner, j.Elevated, j.Query, embedding, limit)
		if e == nil {
			for start := 0; start < len(batch.IDs); start += 256 {
				end := start + 256
				if end > len(batch.IDs) {
					end = len(batch.IDs)
				}
				if e = s.cache.Append(ctx, id, lease, batch.IDs[start:end]); e != nil {
					break
				}
			}
		}
		if e == nil {
			e = s.cache.Advance(ctx, id, lease, batch.Candidates, batch.Complete)
		}
	}
	if e != nil {
		status = "failed"
		reason := "backend"
		if errors.Is(e, context.DeadlineExceeded) {
			reason = "time_limit"
		} else if errors.Is(e, context.Canceled) {
			reason = "cancelled"
		} else if strings.Contains(e.Error(), "capacity") {
			reason = "capacity"
		}
		if reason != "cancelled" {
			slog.Warn("Unified semantic search failed", "session_id", id, "reason", reason)
		}
	}
	// 已失去租约或过期时Finish不会重新创建会话；失败的部分结果也不会被标成ready。
	finish, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	_ = s.cache.Finish(finish, id, lease, status)
}
func (s *SmartSearch) unifiedEmbedding(ctx context.Context, q domain.SmartSearchRequest) (string, bool, error) {
	if q.AssetID != nil {
		// 仅随机以图搜图进入此分支，创建会话和每次翻页都由 scope 核验参考图权限。
		value, err := s.vectors.SmartSearchEmbedding(ctx, *q.AssetID)
		if err != nil {
			return "", true, err
		}
		if value == nil || *value == "" {
			return "", true, errors.New("missing reference embedding")
		}
		return *value, true, nil
	}
	return "", false, nil
}
func (s *UnifiedSearch) scope(ctx context.Context, actor domain.Actor, q domain.SmartSearchRequest) (domain.SmartSearchRequest, error) {
	if actor.SharedLink != nil {
		return q, fault(domain.Invalid, "Unified search requires an account session")
	}
	if q.AssetID != nil && q.Query == nil && shuffleSeed(q) != nil {
		allowed, err := s.smart.assets.allowed(ctx, actor, *q.AssetID)
		if err != nil {
			return q, err
		}
		if !allowed || strings.ToLower(*q.AssetID) != *q.AssetID {
			return q, fault(domain.Invalid, "Not found or no asset.read access")
		}
	} else if q.Query == nil || strings.TrimSpace(*q.Query) == "" || len(*q.Query) > 4096 || q.AssetID != nil {
		return q, fault(domain.Invalid, "A text query is required")
	}
	if q.IsStructured {
		q.Structured.Filter = replaceSmartCondition(q.Structured.Filter, domain.SearchCondition{Field: "trashedAt", Operator: "eq", Value: domain.SearchValue{Kind: domain.SearchDate, Null: true}}, false)
		scoped, e := s.smart.search.structuredScope(ctx, actor, q.Structured)
		q.Structured = scoped
		return q, e
	}
	return q, s.smart.legacyScope(ctx, actor, q.Legacy)
}
func unifiedFingerprint(q domain.SmartSearchRequest, elevated bool) string {
	// HTTP 层从 map 解析条件，重复请求字段遍历顺序可能不同。
	q.Legacy.Terms = slices.Clone(q.Legacy.Terms)
	sort.SliceStable(q.Legacy.Terms, func(i, k int) bool { return q.Legacy.Terms[i].Field < q.Legacy.Terms[k].Field })
	canonical := func(b *domain.SearchBranch) {
		b.Conditions = slices.Clone(b.Conditions)
		sort.SliceStable(b.Conditions, func(i, k int) bool { return b.Conditions[i].Field < b.Conditions[k].Field })
	}
	canonical(&q.Structured.Filter)
	q.Structured.Or = slices.Clone(q.Structured.Or)
	for i := range q.Structured.Or {
		canonical(&q.Structured.Or[i])
	}
	raw, _ := json.Marshal(struct {
		Query    domain.SmartSearchRequest
		Elevated bool
	}{q, elevated})
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func (s *UnifiedSearch) session(ctx context.Context, actor domain.Actor, q domain.SmartSearchRequest, token string) (*domain.UnifiedSession, unifiedCursor, error) {
	elevated := smartElevated(actor)
	fingerprint := unifiedFingerprint(q, elevated)
	if token == "" {
		key := make([]byte, 32)
		if _, e := rand.Read(key); e != nil {
			return nil, unifiedCursor{}, e
		}
		j := &domain.UnifiedSession{ID: domain.NewFutoUUID(), Owner: actor.User.ID, Fingerprint: fingerprint, Key: key, Status: "pending", Query: q, Elevated: elevated}
		if e := s.cache.Create(ctx, *j); e != nil {
			return nil, unifiedCursor{}, e
		}
		if shuffleSeed(q) != nil || s.smart.offline == nil {
			s.schedule(j)
		}
		if shuffleSeed(q) != nil {
			return j, unifiedCursor{Session: j.ID, Phase: "semantic"}, nil
		}
		return j, unifiedCursor{Session: j.ID, Phase: "text", Rank: 4}, nil
	}
	j, c, e := s.cursor(ctx, actor, token)
	if e != nil {
		return nil, c, e
	}
	if j.Fingerprint != fingerprint {
		return nil, c, fault(domain.Invalid, "Invalid search cursor")
	}
	return j, c, nil
}
func (s *UnifiedSearch) Cancel(ctx context.Context, actor domain.Actor, token string) error {
	j, _, e := s.cursor(ctx, actor, token)
	if e != nil {
		return e
	}
	return s.cache.Delete(ctx, j.ID)
}
func (s *UnifiedSearch) cursor(ctx context.Context, actor domain.Actor, token string) (*domain.UnifiedSession, unifiedCursor, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 || len(token) > 2048 {
		return nil, unifiedCursor{}, fault(domain.Invalid, "Invalid search cursor")
	}
	raw, e := base64.RawURLEncoding.DecodeString(parts[0])
	var c unifiedCursor
	if e != nil || json.Unmarshal(raw, &c) != nil {
		return nil, c, fault(domain.Invalid, "Invalid search cursor")
	}
	j, e := s.cache.Load(ctx, c.Session)
	if e != nil {
		return nil, c, e
	}
	if j == nil {
		return nil, c, fault(domain.Conflict, "Search expired; start a new search")
	}
	mac := hmac.New(sha256.New, j.Key)
	_, _ = mac.Write(raw)
	sig, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil || !hmac.Equal(sig, mac.Sum(nil)) || j.Owner != actor.User.ID {
		return nil, c, fault(domain.Invalid, "Invalid search cursor")
	}
	return j, c, nil
}
func unifiedToken(j *domain.UnifiedSession, c unifiedCursor) *string {
	raw, _ := json.Marshal(c)
	mac := hmac.New(sha256.New, j.Key)
	_, _ = mac.Write(raw)
	token := base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return &token
}
func (s *UnifiedSearch) Search(ctx context.Context, actor domain.Actor, input domain.SmartSearchRequest, token string, retry bool) (domain.UnifiedPage, error) {
	q, e := s.scope(ctx, actor, input)
	if e != nil {
		return domain.UnifiedPage{}, e
	}
	size := q.Legacy.Size
	if q.IsStructured {
		size = q.Structured.Size
	}
	if size < 1 || size > 100 {
		return domain.UnifiedPage{}, fault(domain.Invalid, "Search size must be between 1 and 100")
	}
	j, c, e := s.session(ctx, actor, q, token)
	if e != nil {
		return domain.UnifiedPage{}, e
	}
	if q.Query != nil && shuffleSeed(q) == nil && s.smart.offline != nil {
		page, last, err := s.smart.offlinePage(ctx, actor, q, c.After, 0, size)
		out := domain.UnifiedPage{Page: page, Phase: "text", SemanticStatus: "ready"}
		if page.HasNext {
			c.After = last
			out.NextCursor = unifiedToken(j, c)
		}
		return out, err
	}
	if retry && c.Phase == "semantic" && j.Status == "failed" {
		// Claim允许显式重试failed；只由当前持有租约的工作者清理旧的部分列表。
		claimed, err := s.cache.Claim(ctx, j.ID, "retry", j.Candidates)
		if err != nil {
			return domain.UnifiedPage{}, err
		}
		if claimed {
			_ = s.cache.Finish(ctx, j.ID, "retry", "pending")
			j.Status = "pending"
		}
	}
	if j.Status == "pending" {
		s.schedule(j)
	}
	out := domain.UnifiedPage{Phase: c.Phase, SemanticStatus: j.Status, Page: domain.SearchPage{Items: []domain.AssetDetail{}}}
	if c.Phase == "text" {
		page, err := s.store.UnifiedText(ctx, actor.User.ID, smartElevated(actor), q, domain.UnifiedPosition{Rank: c.Rank, AfterID: c.After})
		if err != nil {
			return out, err
		}
		out.Page.Items, e = s.store.UnifiedItems(ctx, actor.User.ID, smartElevated(actor), q, page.IDs, false)
		if e != nil {
			return out, e
		}
		if page.HasNext {
			c.Rank = page.Last.Rank
			c.After = page.Last.AfterID
		} else {
			c.Phase = "semantic"
			c.Rank = 0
			c.After = ""
		}
		if page.HasNext || j.Status != "disabled" {
			out.NextCursor = unifiedToken(j, c)
		}
		return out, nil
	}
	if c.Phase != "semantic" || c.Offset < 0 {
		return out, fault(domain.Invalid, "Invalid search cursor")
	}
	if (j.Status == "pending" && c.Offset >= j.Published) || j.Status == "failed" {
		out.NextCursor = unifiedToken(j, c)
		return out, nil
	}
	if j.Status == "disabled" {
		return out, nil
	}
	available := size + 1
	if j.Status == "pending" && available > j.Published-c.Offset {
		available = j.Published - c.Offset
	}
	ids, e := s.cache.Read(ctx, j.ID, c.Offset, available)
	if e != nil {
		return out, e
	}
	if int64(len(ids)) < size && !j.Complete {
		s.schedule(j)
		out.SemanticStatus = "pending"
		out.NextCursor = unifiedToken(j, c)
		return out, nil
	}
	out.SemanticStatus = "ready"
	more := int64(len(ids)) > size
	if more {
		ids = ids[:size]
	}
	out.Page.Items, e = s.store.UnifiedItems(ctx, actor.User.ID, smartElevated(actor), q, ids, shuffleSeed(q) == nil)
	if e != nil {
		return out, e
	}
	if more || !j.Complete {
		if !more {
			s.schedule(j)
		}
		c.Offset += int64(len(ids))
		out.NextCursor = unifiedToken(j, c)
	}
	return out, nil
}

// LatestText 复用统一搜索权限检查，只查询最新文字命中，不入队、不创建搜索游标。
func (s *UnifiedSearch) LatestText(ctx context.Context, actor domain.Actor, q domain.SmartSearchRequest) (*string, error) {
	if q.AssetID != nil {
		return nil, fault(domain.Invalid, "A text query is required")
	}
	q, e := s.scope(ctx, actor, q)
	if e != nil {
		return nil, e
	}
	if s.smart.offline != nil {
		ids, e := s.smart.offline.SemanticIDs(ctx, actor.User.ID, smartElevated(actor), q, "", 0, 1, true)
		if e != nil || len(ids) == 0 {
			return nil, e
		}
		return &ids[0], nil
	}
	return s.store.UnifiedLatestText(ctx, actor.User.ID, smartElevated(actor), q)
}

func shuffleSeed(q domain.SmartSearchRequest) *uint32 {
	if q.IsStructured {
		return q.Structured.Browse.ShuffleSeed
	}
	return q.Legacy.Browse.ShuffleSeed
}

// 仅缓存有序 ID。文字和语义结果一起洗牌，全部写入后才发布，避免先到的渠道占满首屏。
func (s *UnifiedSearch) prepareShuffle(ctx context.Context, j *domain.UnifiedSession, lease string, seed uint32, embedding string, enabled bool) error {
	if j.Query.AssetID != nil && !enabled {
		return errors.New("smart search disabled")
	}
	var ids []string
	var err error
	if j.Query.Query != nil && s.smart.offline != nil {
		ids, err = s.smart.offline.SemanticIDs(ctx, j.Owner, j.Elevated, j.Query, "", 0, 1100001, false)
	} else {
		ids, err = s.store.UnifiedShuffleBase(ctx, j.Owner, j.Elevated, j.Query, embedding)
	}
	if err != nil {
		return err
	}
	const capacity = 1100000
	if enabled && j.Query.AssetID == nil {
		// 与相关性浏览采用相同的 ANN 扩展策略，保留各轮出现过的候选。
		seen := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			seen[id] = struct{}{}
		}
		for limit := int64(512); ; limit = min(limit*2, capacity+1) {
			batch, err := s.store.UnifiedCandidates(ctx, j.Owner, j.Elevated, j.Query, embedding, limit)
			if err != nil {
				return err
			}
			for _, id := range batch.IDs {
				if _, ok := seen[id]; !ok {
					ids = append(ids, id)
					seen[id] = struct{}{}
				}
			}
			if len(ids) > capacity || (!batch.Complete && limit == capacity+1) {
				return errors.New("search candidate capacity exceeded")
			}
			if batch.Complete {
				break
			}
		}
	}
	if len(ids) > capacity {
		return errors.New("search candidate capacity exceeded")
	}
	sort.Strings(ids)
	rng := randv2.New(randv2.NewPCG(uint64(seed), 0))
	rng.Shuffle(len(ids), func(i, k int) { ids[i], ids[k] = ids[k], ids[i] })
	for i := 0; i < len(ids); i += 256 {
		if err := s.cache.Append(ctx, j.ID, lease, ids[i:min(i+256, len(ids))]); err != nil {
			return err
		}
	}
	return s.cache.Advance(ctx, j.ID, lease, int64(len(ids)), true)
}

// 详情与首屏都重新应用当前账号、锁定范围、相簿权限和查询条件。
func (s *UnifiedSearch) SpeechMatches(ctx context.Context, actor domain.Actor, q domain.SmartSearchRequest, ids []string, after, limit int) (map[string]domain.SpeechMatches, error) {
	store, ok := s.store.(interface {
		SpeechMatches(context.Context, string, bool, domain.SmartSearchRequest, []string, int, int) (map[string]domain.SpeechMatches, error)
	})
	if !ok || q.Query == nil || q.Candidates || len(ids) == 0 {
		return nil, nil
	}
	scoped, err := s.scope(ctx, actor, q)
	if err != nil {
		return nil, err
	}
	return store.SpeechMatches(ctx, actor.User.ID, smartElevated(actor), scoped, ids, after, limit)
}
