package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// LibraryStore 访问原外部库表，原 worker 负责实际扫描、引用删除和原片保留。
type LibraryStore interface {
	// Libraries 在 ctx 下按创建时间列出未删除库。
	Libraries(ctx context.Context) ([]domain.Library, error)
	// Library 在 ctx 下读取 id，缺失返回 ErrNotFound。
	Library(ctx context.Context, id string) (domain.Library, error)
	// CreateLibrary 在 ctx 下为 owner 保存 name/paths/patterns，不隐式验证路径或扫描。
	CreateLibrary(ctx context.Context, owner, name string, paths, patterns []string) (domain.Library, error)
	// UpdateLibrary 在 ctx 下对 id 应用 patch，空 patch 保留源 500 行为。
	UpdateLibrary(ctx context.Context, id string, patch domain.LibraryPatch) (domain.Library, error)
	// DeleteLibrary 在 ctx 下软删除 id，后台任务随后真正移除引用。
	DeleteLibrary(ctx context.Context, id string) error
	// LibraryStatistics 在 ctx 下读取 id 的原统计，不检查库软删除状态。
	LibraryStatistics(ctx context.Context, id string) (domain.LibraryStatistics, error)
}

// LibraryFilesystem 检查 API 容器真实路径；不是调用原 Node API 的代理。
type LibraryFilesystem interface {
	// ValidateLibraryPath 在 ctx 下按媒体根目录、绝对路径、目录类型与读权限校验 path。
	ValidateLibraryPath(ctx context.Context, path string) (domain.LibraryPathValidation, error)
}

// LibraryJobs 向原 library BullMQ 队列投递原任务，不伪造扫描状态。
type LibraryJobs interface {
	// ScanLibrary 在 ctx 下依次投递 id 的 LibrarySyncFilesQueueAll 和 LibrarySyncAssetsQueueAll。
	ScanLibrary(ctx context.Context, id string) error
	// DeleteLibrary 在 ctx 下投递 id 的 LibraryDelete；原 worker 使用 deleteOnDisk=false。
	DeleteLibrary(ctx context.Context, id string) error
}

// LibraryEvents 通知原 serverSideEmit 消费者；备份模块自身仍须单独迁移。
type LibraryEvents interface {
	// LibraryChanged 在 ctx 下发布原 name 的无参数事件；name 只来自应用的三个固定事件。
	LibraryChanged(ctx context.Context, name string) error
}

// ExternalMediaAccess 只确认 path 为数据库中实际登记的外部媒体；资源身份权限在应用层预先检查。
type ExternalMediaAccess interface {
	RegisteredExternalMedia(ctx context.Context, path string) (bool, error)
}
