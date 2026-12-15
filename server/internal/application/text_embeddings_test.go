package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"sync"
	"testing"
)

// embeddingFixtureStore 只记录生命周期读写，保存独立行切片以观察查询是否误走数据库。
type embeddingFixtureStore struct {
	mu                 sync.Mutex
	rows               []domain.TextEmbeddingCacheEntry
	loads, saves       int
	failLoad, failSave bool
	saved              []domain.TextEmbeddingCacheEntry
}

// TextEmbeddingCache 返回测试固定记录，revision/limit 必须与原恢复范围一致；错误只用于验证内存降级。
func (s *embeddingFixtureStore) TextEmbeddingCache(ctx context.Context, revision string, limit int32) ([]domain.TextEmbeddingCacheEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads++
	if limit != 100 {
		return nil, errors.New("invalid restore limit")
	}
	if s.failLoad {
		return nil, errors.New("fixture load failed")
	}
	return append([]domain.TextEmbeddingCacheEntry{}, s.rows...), nil
}

// SaveTextEmbeddingCache 记录真实快照输入；failSave 不修改保存行，调用方仍必须保留内存命中。
func (s *embeddingFixtureStore) SaveTextEmbeddingCache(ctx context.Context, rows []domain.TextEmbeddingCacheEntry) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves++
	if s.failSave {
		return errors.New("fixture save failed")
	}
	s.saved = append([]domain.TextEmbeddingCacheEntry{}, rows...)
	return nil
}

func TestTextEmbeddingsReadOnly(t *testing.T) {
	request := domain.TextEncodingRequest{ModelName: "test", Query: "snow"}
	original := NewTextEmbeddingCache("r1")
	original.Set(request, "[0,1]")
	for _, fail := range []bool{false, true} {
		store := &embeddingFixtureStore{rows: original.Snapshot(), failLoad: fail}
		service := NewTextEmbeddings(t.Context(), store, "r1", true)
		v, ok := service.Lookup(request)
		if ok == fail || (!fail && v != "[0,1]") {
			t.Fatal("restore", fail, v)
		}
		missing := request
		missing.Query = "not indexed"
		if _, ok = service.Lookup(missing); ok {
			t.Fatal("unexpected cache fill")
		}
		store.failSave = true
		service.Flush(t.Context())
		store.failSave = false
		service.Close()
		if store.loads != 1 || (!fail && len(store.saved) != 1) || (fail && store.saves != 0) {
			t.Fatal("snapshot mismatch")
		}
	}
}
