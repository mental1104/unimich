package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// QueueStatus 在 ctx 下为 name 读取实际队列和特定数据库进度；未知队列返回错误，不扫描媒体。
func (s *ManualJobs) QueueStatus(ctx context.Context, name string) (domain.QueueStatus, error) {
	if !domain.ValidQueueName(name) {
		return domain.QueueStatus{}, fault(domain.Invalid, "Invalid queue name")
	}
	result, err := s.producer.QueueSnapshot(ctx, name)
	if err != nil {
		return domain.QueueStatus{}, err
	}
	if name == "metadataExtraction" {
		pending, e := s.producer.PendingLibraryImports(ctx)
		if e != nil {
			return domain.QueueStatus{}, e
		}
		progress, e := s.progress.MetadataQueueProgress(ctx, pending)
		if e != nil {
			return domain.QueueStatus{}, e
		}
		result.MetadataProgress = &progress
	}
	if name == "library" && s.hashIndexEnabled {
		// 原管理轮询复用十秒缓存；锁覆盖刷新以避免同一 API 实例并发扫描整表，失败不更新有效期。
		s.hashMu.Lock()
		defer s.hashMu.Unlock()
		if time.Now().Before(s.hashExpires) {
			value := s.hashCached
			result.ExternalContentHashProgress = &value
		} else {
			value, e := s.progress.ExternalQueueHashProgress(ctx)
			if e != nil {
				return domain.QueueStatus{}, e
			}
			s.hashCached = value
			s.hashExpires = time.Now().Add(10 * time.Second)
			result.ExternalContentHashProgress = &value
		}
	}
	return result, nil
}

// Queues 在 ctx 下按原枚举顺序读取全部队列；任一数据库/Redis 查询失败时整体返回错误，不返回假零计数。
func (s *ManualJobs) Queues(ctx context.Context) ([]domain.QueueStatus, error) {
	result := make([]domain.QueueStatus, 0, len(domain.QueueNames()))
	for _, name := range domain.QueueNames() {
		item, err := s.QueueStatus(ctx, name)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, nil
}

// LegacyQueues 在 ctx 下执行与现代列表相同的真实读取，仅投影旧管理字段；active>0 表示正在执行。
func (s *ManualJobs) LegacyQueues(ctx context.Context) (map[string]domain.QueueLegacyStatus, error) {
	queues, err := s.Queues(ctx)
	if err != nil {
		return nil, err
	}
	result := make(map[string]domain.QueueLegacyStatus, len(queues))
	for _, q := range queues {
		result[q.Name] = domain.QueueLegacyStatus{QueueStatus: domain.QueueLegacyFlags{IsPaused: q.IsPaused, IsActive: q.Statistics.Active > 0}, JobCounts: q.Statistics}
	}
	return result, nil
}

// UpdateQueue 在 ctx 下为 name 应用可选 paused；nil 仅查询，原禁用队列不可恢复，BackgroundTask 不可通过现代接口暂停。
// 修改完成后读取实际状态；读取失败不能回滚已经成功持久化的暂停，与原服务阶段一致。
func (s *ManualJobs) UpdateQueue(ctx context.Context, name string, paused *bool) (domain.QueueStatus, error) {
	if !domain.ValidQueueName(name) {
		return domain.QueueStatus{}, fault(domain.Invalid, "Invalid queue name")
	}
	if paused != nil {
		if !*paused && (name == "videoConversion" || name == "storageTemplateMigration" || name == "migration") {
			return domain.QueueStatus{}, fault(domain.Invalid, "Queue is disabled: "+name)
		}
		var err error
		if *paused {
			if name == "backgroundTask" {
				return domain.QueueStatus{}, fault(domain.Invalid, "The BackgroundTask queue cannot be paused")
			}
			err = s.pauses.PauseQueue(ctx, name, true)
		} else {
			err = s.pauses.ResumeQueue(ctx, name)
		}
		if err != nil {
			return domain.QueueStatus{}, err
		}
	}
	return s.QueueStatus(ctx, name)
}
