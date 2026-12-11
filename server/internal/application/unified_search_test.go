package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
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
func (c *unifiedFakeCache) Claim(_ context.Context, id, lease string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	j, ok := c.sessions[id]
	if !ok || c.leases[id] != "" || j.Status == "ready" || j.Status == "disabled" {
		return false, nil
	}
	c.leases[id] = lease
	j.Status = "pending"
	c.sessions[id] = j
	c.lists[id] = nil
	return true, nil
}
func (c *unifiedFakeCache) Renew(_ context.Context, id, lease string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.leases[id] == lease, nil
}
func (c *unifiedFakeCache) Append(_ context.Context, id, lease string, offset int64, ids []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.leases[id] != lease || int64(len(c.lists[id])) != offset {
		return errors.New("bad append")
	}
	c.lists[id] = append(c.lists[id], ids...)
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
func (s *unifiedFakeStore) UnifiedSnapshot(ctx context.Context, _ string, _ bool, _ domain.SmartSearchRequest, _ string, emit func(string) error) error {
	if s.fail {
		return errors.New("snapshot failed")
	}
	for i := 0; i < 5; i++ {
		if e := emit(fmt.Sprintf("00000000-0000-4000-8000-%012d", i)); e != nil {
			return e
		}
	}
	return nil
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
