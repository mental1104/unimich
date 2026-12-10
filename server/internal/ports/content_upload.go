package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// ContentUploadReadiness 是可选的过渡能力；false 仅用于首次封存前沿用旧上传，错误不能静默绕过门禁。
type ContentUploadReadiness interface {
	Ready(context.Context) (bool, error)
}

// ContentUploadGate 为本次同步上传准备独立内容引用，不将候选是否命中暴露到 API。
type ContentUploadGate interface {
	// Prepare 校验完整存量覆盖、上传文件和精确恢复，返回 binding 与必须调用的指纹锁释放函数。
	Prepare(ctx context.Context, input domain.StagedMedia) (*domain.ContentBinding, func() error, error)
	// Complete 在资产及旧引用事务提交后回收精确的旧受管副本；失败不能报告上传完成。
	Complete(ctx context.Context, binding domain.ContentBinding) error
}

// ContentUploadSelection 按服务端识别的媒体类型选择门禁；false 保留原备份目标，不能只在 Prepare 绕过视频。
type ContentUploadSelection interface {
	ReadyFor(ctx context.Context, input domain.StagedMedia) (bool, error)
}
