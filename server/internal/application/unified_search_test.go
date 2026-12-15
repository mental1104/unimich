package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"sync"
	"testing"
	"time"
)

type unifiedFakeCache struct {
	mu       sync.Mutex
	sessions map[string]domain.UnifiedSession
	lists    map[string][]string
	leases   map[string]string
}

func newUnifiedFakeCache() *unifiedFakeCache {
	return &unifiedFakeCache{sessions: map[string]domain.UnifiedSession{}, lists: map[string][]string{}, leases: map[string]string{}}
}
func (c *unifiedFakeCache) Create(_ context.Context, j domain.UnifiedSession) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessions[j.ID] = j
	return nil
}
func (c *unifiedFakeCache) Load(_ context.Context, id string) (*domain.UnifiedSession, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	j, ok := c.sessions[id]
	if !ok {
		return nil, nil
	}
	return &j, nil
}
func (c *unifiedFakeCache) Claim(_ context.Context, id, lease string, expected int64) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	j, ok := c.sessions[id]
	if !ok || c.leases[id] != "" || j.Complete || j.Candidates != expected || j.Status == "disabled" {
		return false, nil
	}
	c.leases[id] = lease
	j.Status = "pending"
	c.sessions[id] = j
	return true, nil
}
func (c *unifiedFakeCache) Renew(_ context.Context, id, lease string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.leases[id] == lease, nil
}
func (c *unifiedFakeCache) Append(_ context.Context, id, lease string, ids []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.leases[id] != lease {
		return errors.New("bad append")
	}
	for _, idvalue := range ids {
		exists := false
		for _, old := range c.lists[id] {
			if old == idvalue {
				exists = true
				break
			}
		}
		if !exists {
			c.lists[id] = append(c.lists[id], idvalue)
		}
	}
	return nil
}
func (c *unifiedFakeCache) Finish(_ context.Context, id, lease, status string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.leases[id] != lease {
		return nil
	}
	delete(c.leases, id)
	j, exists := c.sessions[id]
	if !exists {
		return nil
	}
	j.Status = status
	c.sessions[id] = j
	return nil
}
func (c *unifiedFakeCache) Advance(_ context.Context, id, lease string, candidates int64, complete bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.leases[id] != lease {
		return nil
	}
	j, ok := c.sessions[id]
	if !ok {
		return nil
	}
	j.Candidates = candidates
	j.Published = int64(len(c.lists[id]))
	j.Complete = complete
	j.Status = "ready"
	c.sessions[id] = j
	delete(c.leases, id)
	return nil
}
func (c *unifiedFakeCache) Read(_ context.Context, id string, offset, size int64) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.lists[id]
	if offset >= int64(len(a)) {
		return nil, nil
	}
	end := offset + size
	if end > int64(len(a)) {
		end = int64(len(a))
	}
	return append([]string{}, a[offset:end]...), nil
}
func (c *unifiedFakeCache) Delete(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sessions, id)
	delete(c.leases, id)
	delete(c.lists, id)
	return nil
}

type unifiedFakeStore struct {
	mu        sync.Mutex
	textCalls []domain.UnifiedPosition
	scopes    []string
	fail      bool
	total     int
	budgets   []int64
}

func (s *unifiedFakeStore) UnifiedText(_ context.Context, _ string, _ bool, _ domain.SmartSearchRequest, p domain.UnifiedPosition) (domain.UnifiedTextPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.textCalls = append(s.textCalls, p)
	if p.AfterID == "" {
		return domain.UnifiedTextPage{IDs: []string{"text1", "text2"}, Last: domain.UnifiedPosition{Rank: 3, AfterID: "text2"}, HasNext: true}, nil
	}
	return domain.UnifiedTextPage{IDs: []string{"text3"}, Last: domain.UnifiedPosition{Rank: 1, AfterID: "text3"}}, nil
}
func (s *unifiedFakeStore) UnifiedCandidates(ctx context.Context, _ string, _ bool, _ domain.SmartSearchRequest, _ string, limit int64) (domain.UnifiedCandidates, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.budgets = append(s.budgets, limit)
	if s.fail {
		return domain.UnifiedCandidates{}, errors.New("candidates failed")
	}
	total := s.total
	if total == 0 {
		total = 5
	}
	count := total
	if int64(count) > limit {
		count = int(limit)
	}
	batch := domain.UnifiedCandidates{Candidates: limit, Complete: int64(total) < limit}
	for i := 0; i < count; i++ {
		batch.IDs = append(batch.IDs, fmt.Sprintf("00000000-0000-4000-8000-%012d", i))
	}
	return batch, nil
}
func (s *unifiedFakeStore) UnifiedItems(_ context.Context, user string, _ bool, _ domain.SmartSearchRequest, ids []string, semantic bool) ([]domain.AssetDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scopes = append(s.scopes, user)
	items := []domain.AssetDetail{}
	for _, id := range ids {
		items = append(items, domain.AssetDetail{ID: id})
	}
	return items, nil
}
func unifiedFixture(t *testing.T) (*UnifiedSearch, *unifiedFakeCache, *unifiedFakeStore, domain.Actor, domain.SmartSearchRequest, chan struct{}) {
	t.Helper()
	cache := newUnifiedFakeCache()
	store := &unifiedFakeStore{}
	smart := &SmartSearch{}
	s := NewUnifiedSearch(context.Background(), smart, store, cache)
	gate := make(chan struct{})
	s.encode = func(ctx context.Context, _ domain.SmartSearchRequest) (string, bool, error) {
		select {
		case <-gate:
			return "[1,0]", true, nil
		case <-ctx.Done():
			return "", true, ctx.Err()
		}
	}
	t.Cleanup(s.Close)
	text := "trip"
	return s, cache, store, domain.Actor{User: domain.User{ID: "owner"}}, domain.SmartSearchRequest{Query: &text, Legacy: domain.MetadataSearch{Page: 1, Size: 2}}, gate
}
func TestUnifiedTextThenStableSemanticPages(t *testing.T) {
	s, _, store, actor, q, gate := unifiedFixture(t)
	ctx := context.Background()
	first, e := s.Search(ctx, actor, q, "", false)
	if e != nil || len(first.Page.Items) != 2 || first.NextCursor == nil {
		t.Fatal(first, e)
	}
	second, e := s.Search(ctx, actor, q, *first.NextCursor, false)
	if e != nil || second.Page.Items[0].ID != "text3" {
		t.Fatal(second, e)
	}
	pending, e := s.Search(ctx, actor, q, *second.NextCursor, false)
	if e != nil || pending.SemanticStatus != "pending" || len(pending.Page.Items) != 0 {
		t.Fatal(pending, e)
	}
	close(gate)
	deadline := time.Now().Add(time.Second)
	var page domain.UnifiedPage
	for time.Now().Before(deadline) {
		page, e = s.Search(ctx, actor, q, *pending.NextCursor, false)
		if e != nil {
			t.Fatal(e)
		}
		if page.SemanticStatus == "ready" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if len(page.Page.Items) != 2 || page.NextCursor == nil {
		t.Fatal(page)
	}
	again, e := s.Search(ctx, actor, q, *pending.NextCursor, false)
	if e != nil || again.Page.Items[0].ID != page.Page.Items[0].ID {
		t.Fatal("same cursor changed", again, e)
	}
	seen := map[string]bool{}
	for {
		for _, item := range page.Page.Items {
			if seen[item.ID] {
				t.Fatal("duplicate", item.ID)
			}
			seen[item.ID] = true
		}
		if page.NextCursor == nil {
			break
		}
		page, e = s.Search(ctx, actor, q, *page.NextCursor, false)
		if e != nil {
			t.Fatal(e)
		}
	}
	if len(seen) != 5 {
		t.Fatal(seen)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.textCalls) != 2 || store.textCalls[1].Rank != 3 || store.textCalls[1].AfterID != "text2" {
		t.Fatal(store.textCalls)
	}
}
func TestUnifiedCursorRejectsOtherUserFilterAndTampering(t *testing.T) {
	s, cache, _, actor, q, _ := unifiedFixture(t)
	ctx := context.Background()
	first, e := s.Search(ctx, actor, q, "", false)
	if e != nil {
		t.Fatal(e)
	}
	other := actor
	other.User.ID = "other"
	if _, e = s.Search(ctx, other, q, *first.NextCursor, false); e == nil {
		t.Fatal("cross-account cursor accepted")
	}
	changed := q
	v := "other"
	changed.Query = &v
	if _, e = s.Search(ctx, actor, changed, *first.NextCursor, false); e == nil {
		t.Fatal("different query accepted")
	}
	if _, e = s.Search(ctx, actor, q, *first.NextCursor+"x", false); e == nil {
		t.Fatal("tampering accepted")
	}
	cache.mu.Lock()
	cache.sessions = map[string]domain.UnifiedSession{}
	cache.mu.Unlock()
	if _, e = s.Search(ctx, actor, q, *first.NextCursor, false); e == nil {
		t.Fatal("expired cursor accepted")
	}
}
func TestUnifiedFailureDoesNotReplaceTextOrLoopAutomatically(t *testing.T) {
	s, cache, store, actor, q, gate := unifiedFixture(t)
	store.fail = true
	close(gate)
	ctx := context.Background()
	first, e := s.Search(ctx, actor, q, "", false)
	if e != nil {
		t.Fatal(e)
	}
	second, e := s.Search(ctx, actor, q, *first.NextCursor, false)
	if e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		page, e := s.Search(ctx, actor, q, *second.NextCursor, false)
		if e != nil {
			t.Fatal(e)
		}
		if page.SemanticStatus == "failed" {
			if page.NextCursor == nil {
				t.Fatal("failure lost retry cursor")
			}
			cache.mu.Lock()
			if len(cache.leases) != 0 {
				t.Fatal("unexpected automatic retry")
			}
			cache.mu.Unlock()
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("failure not surfaced")
}

func TestUnifiedCancelRequiresOwnerAndInvalidatesContinuation(t *testing.T) {
	s, cache, _, actor, q, _ := unifiedFixture(t)
	ctx := context.Background()
	first, e := s.Search(ctx, actor, q, "", false)
	if e != nil {
		t.Fatal(e)
	}
	other := actor
	other.User.ID = "other"
	if e = s.Cancel(ctx, other, *first.NextCursor); e == nil {
		t.Fatal("other owner cancelled session")
	}
	if e = s.Cancel(ctx, actor, *first.NextCursor); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Search(ctx, actor, q, *first.NextCursor, false); e == nil {
		t.Fatal("cancelled cursor remained valid")
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if len(cache.sessions) != 0 {
		t.Fatal("cancel did not free session")
	}
}

func TestUnifiedExplicitRetryKeepsOriginalTextCursor(t *testing.T) {
	s, _, store, actor, q, gate := unifiedFixture(t)
	store.fail = true
	close(gate)
	ctx := context.Background()
	first, e := s.Search(ctx, actor, q, "", false)
	if e != nil {
		t.Fatal(e)
	}
	last, e := s.Search(ctx, actor, q, *first.NextCursor, false)
	if e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		page, e := s.Search(ctx, actor, q, *last.NextCursor, false)
		if e != nil {
			t.Fatal(e)
		}
		if page.SemanticStatus == "failed" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	store.fail = false
	retried, e := s.Search(ctx, actor, q, *last.NextCursor, true)
	if e != nil || retried.SemanticStatus != "pending" {
		t.Fatal(retried, e)
	}
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		page, e := s.Search(ctx, actor, q, *last.NextCursor, false)
		if e != nil {
			t.Fatal(e)
		}
		if page.SemanticStatus == "ready" {
			if len(page.Page.Items) != 2 {
				t.Fatal(page)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("explicit retry did not finish")
}

func TestUnifiedBlankTextDoesNotCreateSession(t *testing.T) {
	s, cache, _, actor, q, _ := unifiedFixture(t)
	ctx := context.Background()
	for _, text := range []string{"", " \n "} {
		q.Query = &text
		if _, e := s.Search(ctx, actor, q, "", false); e == nil {
			t.Fatal("blank text accepted")
		}
	}
	q.Query = nil
	if _, e := s.Search(ctx, actor, q, "", false); e == nil {
		t.Fatal("absent text accepted")
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if len(cache.sessions) != 0 {
		t.Fatal("blank text created semantic work")
	}
}

func TestUnifiedCandidatesExpandOnlyAtTailAndKeepPublishedOrder(t *testing.T) {
	s, cache, store, actor, q, gate := unifiedFixture(t)
	store.total = 1200
	q.Legacy.Size = 100
	close(gate)
	first, e := s.Search(context.Background(), actor, q, "", false)
	if e != nil {
		t.Fatal(e)
	}
	text, e := s.Search(context.Background(), actor, q, *first.NextCursor, false)
	if e != nil {
		t.Fatal(e)
	}
	cursor := *text.NextCursor
	seen := map[string]bool{}
	deadline := time.Now().Add(3 * time.Second)
	var replay string
	for time.Now().Before(deadline) {
		page, e := s.Search(context.Background(), actor, q, cursor, false)
		if e != nil {
			t.Fatal(e)
		}
		if len(page.Page.Items) == 0 && page.NextCursor != nil {
			time.Sleep(time.Millisecond)
			continue
		}
		if len(seen) == 0 {
			replay = cursor
			store.mu.Lock()
			if len(store.budgets) != 1 || store.budgets[0] != 512 {
				t.Fatal("eagerly expanded", store.budgets)
			}
			store.mu.Unlock()
		}
		for _, item := range page.Page.Items {
			if seen[item.ID] {
				t.Fatal("duplicate after overlapping expansion", item.ID)
			}
			seen[item.ID] = true
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if len(seen) != 1200 {
		t.Fatal("lost candidate pages", len(seen))
	}
	again, e := s.Search(context.Background(), actor, q, replay, false)
	if e != nil || len(again.Page.Items) != 100 || again.Page.Items[0].ID != "00000000-0000-4000-8000-000000000000" {
		t.Fatal("published prefix changed", again, e)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if fmt.Sprint(store.budgets) != "[512 1024 2048]" {
		t.Fatal("stale jobs or unbounded expansion", store.budgets)
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	for _, j := range cache.sessions {
		if !j.Complete {
			t.Fatal("not exhausted")
		}
	}
}

func TestUnifiedPublishedPagesStayReadableWhileExtensionIsUnpublished(t *testing.T) {
	s, cache, store, actor, q, gate := unifiedFixture(t)
	store.total = 1200
	q.Legacy.Size = 100
	close(gate)
	first, e := s.Search(context.Background(), actor, q, "", false)
	if e != nil {
		t.Fatal(e)
	}
	text, e := s.Search(context.Background(), actor, q, *first.NextCursor, false)
	if e != nil {
		t.Fatal(e)
	}
	token := *text.NextCursor
	deadline := time.Now().Add(time.Second)
	var page domain.UnifiedPage
	for time.Now().Before(deadline) {
		page, e = s.Search(context.Background(), actor, q, token, false)
		if e != nil {
			t.Fatal(e)
		}
		if len(page.Page.Items) > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if len(page.Page.Items) != 100 {
		t.Fatal(page)
	}
	j, c, e := s.cursor(context.Background(), actor, token)
	if e != nil {
		t.Fatal(e)
	}
	if ok, e := cache.Claim(context.Background(), j.ID, "held-extension", 512); e != nil || !ok {
		t.Fatal(ok, e)
	}
	for i := 0; i < 100; i++ {
		_ = cache.Append(context.Background(), j.ID, "held-extension", []string{fmt.Sprintf("00000000-0000-4000-8000-%012d", 10000+i)})
	}
	replay, e := s.Search(context.Background(), actor, q, token, false)
	if e != nil || len(replay.Page.Items) != 100 || replay.Page.Items[0].ID != page.Page.Items[0].ID {
		t.Fatal("published page blocked or changed", replay, e)
	}
	c.Offset = 500
	tail, e := s.Search(context.Background(), actor, q, *unifiedToken(j, c), false)
	if e != nil || len(tail.Page.Items) != 0 || tail.SemanticStatus != "pending" {
		t.Fatal("unpublished rows escaped", tail, e)
	}
}

func (s *unifiedFakeStore) UnifiedLatestText(_ context.Context, _ string, _ bool, _ domain.SmartSearchRequest) (*string, error) {
	id := "latest-text"
	return &id, nil
}

// 封面预览不创建持久化搜索会话或启动编码任务。
func TestUnifiedLatestTextPreviewDoesNotQueue(t *testing.T) {
	s, cache, store, actor, q, _ := unifiedFixture(t)
	s.encode = func(context.Context, domain.SmartSearchRequest) (string, bool, error) {
		t.Error("cover preview must not encode")
		return "", false, nil
	}
	id, e := s.LatestText(context.Background(), actor, q)
	if e != nil || id == nil || *id != "latest-text" {
		t.Fatal(id, e)
	}
	if len(cache.sessions) != 0 || len(store.textCalls) != 0 {
		t.Fatal("preview created paged search state")
	}
	q.Query = nil
	if _, e = s.LatestText(context.Background(), actor, q); e == nil {
		t.Fatal("blank query accepted")
	}
}

func (s *unifiedFakeStore) UnifiedShuffleBase(context.Context, string, bool, domain.SmartSearchRequest, string) ([]string, error) {
	return []string{"text1", "text2", "text3"}, nil
}
func TestUnifiedShuffle(t *testing.T) {
	s, _, store, actor, q, gate := unifiedFixture(t)
	store.total = 554
	seed := uint32(1234)
	q.Legacy.Browse = domain.AlbumBrowse{Order: "random", ShuffleSeed: &seed}
	q.Legacy.Size = 60
	ctx := context.Background()
	initial, e := s.Search(ctx, actor, q, "", false)
	if e != nil || initial.SemanticStatus != "pending" || initial.NextCursor == nil || len(initial.Page.Items) != 0 {
		t.Fatal(initial, e)
	}
	close(gate)
	token := *initial.NextCursor
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		p, err := s.Search(ctx, actor, q, token, false)
		if err != nil {
			t.Fatal(err)
		}
		if p.SemanticStatus == "pending" {
			time.Sleep(time.Millisecond)
			continue
		}
		if len(p.Page.Items) > 60 || p.SemanticStatus != "ready" {
			t.Fatal(p)
		}
		if len(seen) == 0 {
			again, err := s.Search(ctx, actor, q, token, false)
			if err != nil || len(p.Page.Items) != 60 || again.Page.Items[0].ID != p.Page.Items[0].ID || p.Page.Items[0].ID == "text1" {
				t.Fatal("unstable shuffle", err)
			}
			other := uint32(23)
			changed := q
			changed.Legacy.Browse.ShuffleSeed = &other
			if _, err = s.Search(ctx, actor, changed, token, false); err == nil {
				t.Fatal("changed seed accepted")
			}
		}
		for _, item := range p.Page.Items {
			if seen[item.ID] {
				t.Fatal("duplicate", item.ID)
			}
			seen[item.ID] = true
		}
		if p.NextCursor == nil {
			break
		}
		token = *p.NextCursor
	}
	if len(seen) != 557 || !seen["text3"] || !seen["00000000-0000-4000-8000-000000000553"] {
		t.Fatal("missing results", len(seen))
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.budgets) != 2 || len(store.textCalls) != 0 {
		t.Fatal("repeated ranking", store.budgets)
	}
}

func TestUnifiedShuffleFilterOrder(t *testing.T) {
	q := domain.SmartSearchRequest{IsStructured: true}
	q.Structured.Filter.Conditions = []domain.SearchCondition{{Field: "visibility"}, {Field: "iso"}}
	first := unifiedFingerprint(q, false)
	if q.Structured.Filter.Conditions[0].Field != "visibility" {
		t.Fatal("mutated query")
	}
	q.Structured.Filter.Conditions = []domain.SearchCondition{{Field: "iso"}, {Field: "visibility"}}
	if unifiedFingerprint(q, false) != first {
		t.Fatal("field order changed cursor scope")
	}
}

type shuffleReferenceAccess struct {
	ports.AssetReadStore
	allowed bool
}

func (a *shuffleReferenceAccess) CanReadMedia(context.Context, string, string, bool) (bool, error) {
	return a.allowed, nil
}

func TestUnifiedShuffleReferenceRevocation(t *testing.T) {
	s, _, _, actor, q, gate := unifiedFixture(t)
	access := &shuffleReferenceAccess{}
	s.smart.assets = NewAssetRead(access, nil, nil)
	id := domain.NewFutoUUID()
	seed := uint32(42)
	q.Legacy.Browse = domain.AlbumBrowse{Order: "random", ShuffleSeed: &seed}
	q.Query = nil
	q.AssetID = &id
	ctx := context.Background()
	if _, err := s.Search(ctx, actor, q, "", false); err == nil {
		t.Fatal("unauthorized reference accepted")
	}
	access.allowed = true
	close(gate)
	first, err := s.Search(ctx, actor, q, "", false)
	if err != nil || first.NextCursor == nil {
		t.Fatal(first, err)
	}
	access.allowed = false
	if _, err = s.Search(ctx, actor, q, *first.NextCursor, false); err == nil {
		t.Fatal("revoked reference accepted")
	}
}

type offlineFixture struct {
	ports.SemanticStore
	reads int
}

func (f *offlineFixture) SemanticIDs(_ context.Context, _ string, _ bool, q domain.SmartSearchRequest, after string, _ int64, _ int64, _ bool) ([]string, error) {
	f.reads++
	if after != "" || *q.Query == "not-indexed" {
		return nil, nil
	}
	return []string{"a", "b", "c"}, nil
}
func (f *offlineFixture) UnifiedItems(_ context.Context, _ string, _ bool, _ domain.SmartSearchRequest, ids []string, _ bool) ([]domain.AssetDetail, error) {
	var out []domain.AssetDetail
	for _, id := range ids {
		out = append(out, domain.AssetDetail{ID: id})
	}
	return out, nil
}
func TestOfflineQueriesNeverScheduleEncoding(t *testing.T) {
	s, _, _, actor, q, _ := unifiedFixture(t)
	f := &offlineFixture{}
	s.smart.offline = f
	calls := make(chan struct{}, 4)
	s.encode = func(context.Context, domain.SmartSearchRequest) (string, bool, error) {
		calls <- struct{}{}
		return "", false, nil
	}
	first, e := s.Search(t.Context(), actor, q, "", false)
	if e != nil || first.NextCursor == nil || len(first.Page.Items) != 2 {
		t.Fatal(first, e)
	}
	second, e := s.Search(t.Context(), actor, q, *first.NextCursor, false)
	if e != nil || second.NextCursor != nil {
		t.Fatal(second, e)
	}
	q.Candidates = true
	if _, e = s.Search(t.Context(), actor, q, *first.NextCursor, false); e == nil {
		t.Fatal("cross-tier cursor")
	}
	q.Candidates = false
	missing := "not-indexed"
	q.Query = &missing
	if _, e = s.Search(t.Context(), actor, q, "", false); e != nil {
		t.Fatal(e)
	}
	s.Close()
	if f.reads != 3 || len(calls) != 0 {
		t.Fatal(f.reads, len(calls))
	}
}
