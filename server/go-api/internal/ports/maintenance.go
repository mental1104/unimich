package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// MaintenanceStore 随 ctx 读写原模式记录；不修改管理员、照片或迁移账本。
type MaintenanceStore interface {
	ReadMaintenance(ctx context.Context) (domain.MaintenanceState, error)
	SaveMaintenance(ctx context.Context, state domain.MaintenanceState) error
	HasAdmin(ctx context.Context) (bool, error)
}

// InstallDetector 读取六个原存储目录，并按原机制尝试覆盖已有 .immich 标记；不创建缺失标记。
type InstallDetector interface {
	DetectInstall(ctx context.Context) ([]domain.InstallFolder, error)
}

// MaintenanceEvents 发布原 Redis 服务端重启和客户端状态事件，ctx 控制发布，不承诺离线送达。
type MaintenanceEvents interface {
	MaintenanceRestart(ctx context.Context, active bool) error
	MaintenanceStatus(ctx context.Context, status domain.MaintenanceStatus) error
}
