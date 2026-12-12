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
	smart  *SmartSearch
	store  ports.UnifiedSearchStore
	cache  ports.UnifiedSearchCache
	encode func(context.Context, domain.SmartSearchRequest) (string, bool, error)
	ctx    context.Context
	cancel context.CancelFunc
	queue  chan unifiedWork
	wg     sync.WaitGroup
}

func NewUnifiedSearch(parent context.Context, smart *SmartSearch, store ports.UnifiedSearchStore, cache ports.UnifiedSearchCache) *UnifiedSearch {
	ctx, cancel := context.WithCancel(parent)
	s := &UnifiedSearch{smart: smart, store: store, cache: cache, encode: smart.unifiedEmbedding, ctx: ctx, cancel: cancel, queue: make(chan unifiedWork, 16)}
	s.wg.Add(1)
	go s.work()
	return s
}
func (s *UnifiedSearch) Close() { s.cancel(); s.wg.Wait() }

type unifiedWork struct {
	id         string
	candidates int64
}

func (s *UnifiedSearch) schedule(id string, candidates int64) {
	select {
	case s.queue <- unifiedWork{id, candidates}:
	default:
	}
}
func (s *UnifiedSearch) work() {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case id := <-s.queue:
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
	if !enabled && e == nil {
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
	config, e := s.info.Configuration(ctx, "admin", false)
	if e != nil {
		return "", true, e
	}
	enabled, _ := configValue(config, "machineLearning", "enabled").(bool)
	clip, _ := configValue(config, "machineLearning", "clip", "enabled").(bool)
	if !enabled || !clip {
		return "", false, nil
	}
	if e = s.configureModels(config); e != nil {
		return "", true, e
	}
	model, _ := configValue(config, "machineLearning", "clip", "modelName").(string)
	embedding, e := s.embedding(ctx, domain.Actor{}, q, model)
	return embedding, true, e
}
func (s *UnifiedSearch) scope(ctx context.Context, actor domain.Actor, q domain.SmartSearchRequest) (domain.SmartSearchRequest, error) {
	if actor.SharedLink != nil {
		return q, fault(domain.Invalid, "Unified search requires an account session")
	}
	if q.Query == nil || strings.TrimSpace(*q.Query) == "" || len(*q.Query) > 4096 || q.AssetID != nil {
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
		s.schedule(j.ID, j.Candidates)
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
		s.schedule(j.ID, j.Candidates)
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
		s.schedule(j.ID, j.Candidates)
		out.SemanticStatus = "pending"
		out.NextCursor = unifiedToken(j, c)
		return out, nil
	}
	out.SemanticStatus = "ready"
	more := int64(len(ids)) > size
	if more {
		ids = ids[:size]
	}
	out.Page.Items, e = s.store.UnifiedItems(ctx, actor.User.ID, smartElevated(actor), q, ids, true)
	if e != nil {
		return out, e
	}
	if more || !j.Complete {
		if !more {
			s.schedule(j.ID, j.Candidates)
		}
		c.Offset += int64(len(ids))
		out.NextCursor = unifiedToken(j, c)
	}
	return out, nil
}

// LatestText 复用统一搜索权限检查，只查询最新文字命中，不入队、不创建搜索游标。
func (s *UnifiedSearch) LatestText(ctx context.Context, actor domain.Actor, q domain.SmartSearchRequest) (*string, error) {
	q, e := s.scope(ctx, actor, q)
	if e != nil {
		return nil, e
	}
	return s.store.UnifiedLatestText(ctx, actor.User.ID, smartElevated(actor), q)
}
