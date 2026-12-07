package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// QueueProgressReader 只读原数据库全局进度，不生成任务、不更新资产或执行迁移。
type QueueProgressReader interface {
	// MetadataQueueProgress 在 ctx 的取消/超时范围内统计原账本；pending 为已去重图库/路径，返回完整节点及元数据计数。
	MetadataQueueProgress(ctx context.Context, pending []domain.LibraryImportPath) (domain.MetadataProgress, error)
	// ExternalQueueHashProgress 在 ctx 下读取全部未软删除外部图库资产指纹数量，不自行启用索引。
	ExternalQueueHashProgress(ctx context.Context) (domain.ExternalHashProgress, error)
}
