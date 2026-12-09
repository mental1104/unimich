package application

import (
	"context"
	"sync"
)

// workerConfigurationState 是单个 worker 角色共享的完整配置快照；与 API 默认每次读取的入口分开。
// gate 串行化加载/失效，允许等待者取消；value 返回给内部用例只读，重新加载替换整个快照。
type workerConfigurationState struct {
	once  sync.Once
	gate  chan struct{}
	value map[string]any
}

// WorkerConfiguration 在 ctx 下按原 withCache 选择借用共享快照或重读完整配置；重读同时刷新其他任务的缓存。
// 同一角色内的用例必须共用 ServerInfo，避免每个处理器单独维护配置副本；调用者不能修改返回 map。
func (s *ServerInfo) WorkerConfiguration(ctx context.Context, withCache bool) (map[string]any, error) {
	s.workerConfiguration.once.Do(func() { s.workerConfiguration.gate = make(chan struct{}, 1) })
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case s.workerConfiguration.gate <- struct{}{}:
	}
	defer func() { <-s.workerConfiguration.gate }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if withCache && s.workerConfiguration.value != nil {
		return s.workerConfiguration.value, nil
	}
	value, err := s.Configuration(ctx, "all", false)
	if err != nil {
		return nil, err
	}
	s.workerConfiguration.value = value
	return value, nil
}

// ClearWorkerConfigurationCache 对应原 ConfigUpdate 的 clearConfigCache；只失效，不在事件中额外读取或写配置。
// ctx 取消时不改变缓存；此方法必须由后续完整 worker 配置事件入口调用。
func (s *ServerInfo) ClearWorkerConfigurationCache(ctx context.Context) error {
	s.workerConfiguration.once.Do(func() { s.workerConfiguration.gate = make(chan struct{}, 1) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.workerConfiguration.gate <- struct{}{}:
	}
	defer func() { <-s.workerConfiguration.gate }()
	if err := ctx.Err(); err != nil {
		return err
	}
	s.workerConfiguration.value = nil
	return nil
}
