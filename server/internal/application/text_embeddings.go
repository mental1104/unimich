package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
	"sync"
	"time"
)

// TextEmbeddings 组合原内存 LRU 与可选后台快照；查询命中路径不访问数据库，不合并原本允许的并发编码。
// 拥有五分钟时钟，借用 store；必须在数据库关闭前 Close。
type TextEmbeddings struct {
	parent     context.Context
	cache      *TextEmbeddingCache
	store      ports.TextEmbeddingCacheStore
	persistent bool
	cancel     context.CancelFunc
	done       chan struct{}
	flushMu    sync.Mutex
	flushing   chan struct{}
}

// NewTextEmbeddings 使用 parent/store/revision/persistent 恢复同世代缓存；失败只退回内存并保留搜索可用。
// parent 决定时钟退出，恢复只在 persistent=true 时读数据库，不写查询明文。
func NewTextEmbeddings(parent context.Context, store ports.TextEmbeddingCacheStore, revision string, persistent bool) *TextEmbeddings {
	s := &TextEmbeddings{parent: parent, cache: NewTextEmbeddingCache(revision), store: store, persistent: persistent, done: make(chan struct{})}
	if persistent {
		rows, e := store.TextEmbeddingCache(parent, revision, textEmbeddingCapacity)
		if e != nil {
			slog.Warn("Text embedding cache restore failed; continuing with memory cache")
		} else {
			s.cache.Restore(rows)
		}
	}
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	go func() {
		defer close(s.done)
		if !persistent {
			<-ctx.Done()
			return
		}
		timer := time.NewTicker(5 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				s.Flush(ctx)
			}
		}
	}()
	return s
}

// Lookup 旧向量只读，未命中没有编码器可调用。
func (s *TextEmbeddings) Lookup(request domain.TextEncodingRequest) (string, bool) {
	return s.cache.Get(request)
}

// Flush 在 ctx 下保存独立快照，合并重叠刷新；数据库错误不清空内存或传播成搜索请求失败。
// 只在 persistent 模式写库，等待者取消不会取消另一调用方已经开始的保存。
func (s *TextEmbeddings) Flush(ctx context.Context) {
	if !s.persistent {
		return
	}
	s.flushMu.Lock()
	if active := s.flushing; active != nil {
		s.flushMu.Unlock()
		select {
		case <-active:
		case <-ctx.Done():
		}
		return
	}
	rows := s.cache.Snapshot()
	if len(rows) == 0 {
		s.flushMu.Unlock()
		return
	}
	done := make(chan struct{})
	s.flushing = done
	s.flushMu.Unlock()
	if e := s.store.SaveTextEmbeddingCache(ctx, rows); e != nil {
		slog.Warn("Text embedding cache snapshot failed; retaining memory cache")
	}
	s.flushMu.Lock()
	close(done)
	s.flushing = nil
	s.flushMu.Unlock()
}

// Close 停止时钟，等待在途保存后再保存最新快照；关闭顺序不能让取消父 context 跳过原退出快照。
func (s *TextEmbeddings) Close() {
	s.cancel()
	<-s.done
	s.flushMu.Lock()
	active := s.flushing
	s.flushMu.Unlock()
	if active != nil {
		<-active
	}
	s.Flush(context.WithoutCancel(s.parent))
}
