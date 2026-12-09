package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerCLIPConfiguration 实现原SmartInfoService配置初始化/更新，使用角色同一个512锁状态。
type WorkerCLIPConfiguration struct {
	store ports.WorkerCLIPConfigurationStore
}

// NewWorkerCLIPConfiguration 借用真实store；构造不查询、清空或迁移向量。
func NewWorkerCLIPConfiguration(store ports.WorkerCLIPConfigurationStore) (*WorkerCLIPConfiguration, error) {
	if store == nil {
		return nil, errors.New("worker CLIP configuration store required")
	}
	return &WorkerCLIPConfiguration{store}, nil
}

// Configure 在ctx下仅对启用CLIP执行原维数/模型切换；old=nil表示初始化，不把初始化误当模型切换。
// 维数变化复用原两事务重置；同维模型名变化truncate，不自动重建索引作业或回滚已提交的第一事务。
func (s *WorkerCLIPConfiguration) Configure(ctx context.Context, current ports.WorkerSmartSearchPolicy, old *ports.WorkerSmartSearchPolicy) error {
	if !current.Enabled {
		return ctx.Err()
	}
	return s.store.WithWorkerCLIPConfigurationLock(ctx, func() error {
		size, err := WorkerSmartSearchDimension(current.ModelName)
		if err != nil {
			return err
		}
		actual, err := s.store.WorkerCLIPConfigurationDimension(ctx)
		if err != nil {
			return err
		}
		if actual < 1 || actual > 65536 {
			actual = 512
		}
		if actual != size {
			return s.store.ResetWorkerSmartSearchDimension(ctx, size)
		}
		if old != nil && old.ModelName != current.ModelName {
			return s.store.ClearWorkerCLIPConfiguration(ctx)
		}
		return nil
	})
}
