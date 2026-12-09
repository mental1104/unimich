package postgres

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerVectorState 保存原进程内CLIP锁和两个索引探针；配置、推理任务与判重必须借用同一实例。
type WorkerVectorState struct {
	*WorkerSmartSearchStore
	gate        chan struct{}
	clip, faces atomic.Int64
	extension   string
}

// NewWorkerVectorState 为已确定的vector/vchord建立共享状态，不查询或重置数据库；原初始probes均为1。
// pool至少两个连接，避免会话锁与独立业务查询相互等待；真实完整角色另需预算长期锁与并发任务。
func NewWorkerVectorState(pool *pgxpool.Pool, extension string) (*WorkerVectorState, error) {
	if pool == nil || pool.Config().MaxConns < 2 {
		return nil, errors.New("worker vector state requires two database connections")
	}
	s := &WorkerVectorState{gate: make(chan struct{}, 1), extension: extension}
	s.clip.Store(1)
	s.faces.Store(1)
	store, err := NewWorkerSmartSearchStore(pool, extension, s.WaitCLIPDimension, s.ResetCLIPProbes)
	if err != nil {
		return nil, err
	}
	s.WorkerSmartSearchStore = store
	return s, nil
}

// CLIPProbes 返回当前进程CLIP探针，不访问数据库或改变查询状态。
func (s *WorkerVectorState) CLIPProbes() int { return int(s.clip.Load()) }

// FaceProbes 返回当前进程人脸探针，与实际索引初始化的结果共享。
func (s *WorkerVectorState) FaceProbes() int { return int(s.faces.Load()) }

// ResetCLIPProbes 在原第二个维数事务提交后恢复探针1，不清空或重建向量。
func (s *WorkerVectorState) ResetCLIPProbes() { s.clip.Store(1) }

// SetProbes 供实际数据库索引初始化登记原计算结果；非法计数报错，不能静默写成可运行状态。
func (s *WorkerVectorState) SetProbes(clip, faces int) error {
	if clip < 1 || faces < 1 {
		return errors.New("invalid worker vector probes")
	}
	s.clip.Store(int64(clip))
	s.faces.Store(int64(faces))
	return nil
}

// WaitCLIPDimension 在ctx下等待本进程的512配置操作结束，取得后立即释放，不另取数据库连接。
func (s *WorkerVectorState) WaitCLIPDimension(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.gate <- struct{}{}:
	}
	<-s.gate
	return ctx.Err()
}

// WithWorkerCLIPConfigurationLock 串行取得本地门与原512 PG会话锁；callback借用其他连接完成原独立事务。
// ctx取消可终止等待；获取/释放状态不明时把锁连接脱池关闭，避免把仍持锁的连接交回业务。
func (s *WorkerVectorState) WithWorkerCLIPConfigurationLock(ctx context.Context, callback func() error) (err error) {
	if callback == nil {
		return errors.New("worker CLIP configuration callback required")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.gate <- struct{}{}:
	}
	defer func() { <-s.gate }()
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer connection.Release()
	queries := sqlcgen.New(connection)
	if err = queries.WorkerCLIPConfigurationLock(ctx); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Hijack().Close(cleanup)
		return workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		released, releaseErr := queries.WorkerCLIPConfigurationUnlock(cleanup)
		if releaseErr != nil || !released {
			_ = connection.Hijack().Close(cleanup)
			if releaseErr == nil {
				releaseErr = errors.New("worker CLIP configuration lock was lost")
			}
			err = workerStoreFailure(releaseErr)
		}
	}()
	return callback()
}

// WorkerCLIPConfigurationDimension 在ctx下读取原首个embedding列维数；应用层负责原非法值回退。
func (s *WorkerVectorState) WorkerCLIPConfigurationDimension(ctx context.Context) (int, error) {
	// 系统目录属于数据库本身，不向sqlc业务schema伪造pg_attribute/pg_class表。
	var value int32
	err := s.pool.QueryRow(ctx, `SELECT COALESCE((SELECT f.atttypmod FROM pg_attribute f JOIN pg_class c ON c.oid=f.attrelid WHERE c.relkind='r'::char AND f.attnum>0 AND c.relname='smart_search' AND f.attname='embedding' LIMIT 1),512)::integer`).Scan(&value)
	return int(value), workerStoreFailure(err)
}

// ClearWorkerCLIPConfiguration 在同维模型切换时执行原TRUNCATE，不自动补任务或重置probe。
func (s *WorkerVectorState) ClearWorkerCLIPConfiguration(ctx context.Context) error {
	return workerStoreFailure(s.queries.WorkerCLIPConfigurationClear(ctx))
}

var _ ports.WorkerCLIPConfigurationStore = (*WorkerVectorState)(nil)
