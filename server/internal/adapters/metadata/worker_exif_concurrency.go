package metadata

import (
	"context"
	"errors"
	"sync"
)

// WorkerExifConcurrency 迁移原setMaxProcs共享容量；降低上限不杀死已经运行的命令。
// 只在容量变化或命令退出时唤醒等待者，没有计时轮询，容量由角色配置生命周期管理。
type WorkerExifConcurrency struct {
	mutex         sync.Mutex
	limit, active int
	changed       chan struct{}
}

// NewWorkerExifConcurrency 以正整数limit构造进程配额；不启动子进程，返回对象可并发使用。
func NewWorkerExifConcurrency(limit int) (*WorkerExifConcurrency, error) {
	if limit < 1 {
		return nil, errors.New("invalid worker ExifTool concurrency")
	}
	return &WorkerExifConcurrency{limit: limit, changed: make(chan struct{})}, nil
}

// Configure 在ctx有效时修改后续命令容量；在途命令保留原context及释放责任。
func (s *WorkerExifConcurrency) Configure(ctx context.Context, limit int) error {
	if limit < 1 {
		return errors.New("invalid worker ExifTool concurrency")
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if limit != s.limit {
		s.limit = limit
		close(s.changed)
		s.changed = make(chan struct{})
	}
	return nil
}

// Acquire 在ctx下等待共享名额；成功返回幂等release，调用方必须等命令实际结束才释放。
func (s *WorkerExifConcurrency) Acquire(ctx context.Context) (func(), error) {
	for {
		s.mutex.Lock()
		if err := ctx.Err(); err != nil {
			s.mutex.Unlock()
			return nil, err
		}
		if s.active < s.limit {
			s.active++
			s.mutex.Unlock()
			var once sync.Once
			// 完成命令广播可用名额，防止取消等待或降低上限时持有旧的通知channel。
			return func() {
				once.Do(func() {
					s.mutex.Lock()
					defer s.mutex.Unlock()
					s.active--
					close(s.changed)
					s.changed = make(chan struct{})
				})
			}, nil
		}
		changed := s.changed
		s.mutex.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}
