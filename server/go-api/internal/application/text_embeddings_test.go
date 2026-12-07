package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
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

// embeddingFixtureEncoder 返回区分调用次数的固定向量，不执行真正模型推理。
type embeddingFixtureEncoder struct {
	calls int
	fail  bool
}

// EncodeText 在 ctx 下模拟一次编码，只将失败传播给调用方，不自行缓存或写库。
func (s *embeddingFixtureEncoder) EncodeText(ctx context.Context, request domain.TextEncodingRequest) (string, error) {
	s.calls++
	if s.fail {
		return "", errors.New("fixture model failed")
	}
	return "[1,0]", nil
}

// TestTextEmbeddingsMemoryPath 验证关闭持久化时启动、命中、刷新和退出均不访问数据库；模型失败不能缓存成功。
func TestTextEmbeddingsMemoryPath(t *testing.T) {
	store, encoder := &embeddingFixtureStore{}, &embeddingFixtureEncoder{}
	service := NewTextEmbeddings(context.Background(), store, encoder, "1970", false)
	request := domain.TextEncodingRequest{ModelName: "1970", Query: "snow"}
	for n := 0; n < 2; n++ {
		if v, e := service.EncodeText(context.Background(), request); e != nil || v != "[1,0]" {
			t.Fatalf("encoding %q %v", v, e)
		}
	}
	service.Flush(context.Background())
	if encoder.calls != 1 || store.loads != 0 || store.saves != 0 {
		t.Fatal("cache hit entered model or database")
	}
	encoder.fail = true
	request.Query = "new snow"
	if _, e := service.EncodeText(context.Background(), request); e == nil {
		t.Fatal("failed encoder accepted")
	}
	encoder.fail = false
	if _, e := service.EncodeText(context.Background(), request); e != nil || encoder.calls != 3 {
		t.Fatal("failed value cached")
	}
	service.Close()
	if store.loads != 0 || store.saves != 0 {
		t.Fatal("disabled persistence wrote database on shutdown")
	}
}

// TestTextEmbeddingsRestoreAndFailure 核对恢复命中、保存失败不清空内存、停用父 context 后仍执行原退出快照。
func TestTextEmbeddingsRestoreAndFailure(t *testing.T) {
	request := domain.TextEncodingRequest{ModelName: "1970", Query: "snow"}
	original := NewTextEmbeddingCache("r1")
	original.Set(request, "[0,1]")
	store, encoder := &embeddingFixtureStore{rows: original.Snapshot()}, &embeddingFixtureEncoder{}
	ctx, cancel := context.WithCancel(context.Background())
	service := NewTextEmbeddings(ctx, store, encoder, "r1", true)
	v, e := service.EncodeText(ctx, request)
	if e != nil || v != "[0,1]" || encoder.calls != 0 || store.loads != 1 {
		t.Fatal("persisted vector not restored")
	}
	store.failSave = true
	service.Flush(ctx)
	if _, e = service.EncodeText(ctx, request); e != nil || encoder.calls != 0 {
		t.Fatal("save failure lost memory cache")
	}
	store.failSave = false
	cancel()
	service.Close()
	if store.saves != 2 || len(store.saved) != 1 || store.saved[0].Embedding != "[0,1]" {
		t.Fatal("latest shutdown snapshot missing")
	}
}

// TestTextEmbeddingsRestoreFailure 验证启动恢复失败后仍允许实际模型请求并保存本代新向量。
func TestTextEmbeddingsRestoreFailure(t *testing.T) {
	store, encoder := &embeddingFixtureStore{failLoad: true}, &embeddingFixtureEncoder{}
	service := NewTextEmbeddings(context.Background(), store, encoder, "1970", true)
	if _, e := service.EncodeText(context.Background(), domain.TextEncodingRequest{ModelName: "1970", Query: "snow"}); e != nil {
		t.Fatal(e)
	}
	service.Close()
	if encoder.calls != 1 || store.loads != 1 || store.saves != 1 || len(store.saved) != 1 {
		t.Fatal("restore failure blocked memory fallback")
	}
}
