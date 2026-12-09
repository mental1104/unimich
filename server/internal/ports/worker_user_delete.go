package ports

import (
	"context"
	"time"
)

// WorkerDeletingUser 是后台永久删除需要的数据库快照，不包含凭据或可被请求任意指定的目录。
type WorkerDeletingUser struct {
	ID           string
	StorageLabel *string
	DeletedAt    *time.Time
}

// WorkerUserDeletionStore 保留原读取、相册硬删除、用户硬删除三步；写操作各自自动提交。
type WorkerUserDeletionStore interface {
	WorkerDeletingUser(ctx context.Context, id string) (*WorkerDeletingUser, error)
	DeleteWorkerUserAlbums(ctx context.Context, id string) error
	DeleteWorkerUser(ctx context.Context, id string) error
}

// WorkerUserFolder 限定原服务的五类目录；持久化数据库和挂载中的名称不因迁移改变。
type WorkerUserFolder string

const (
	WorkerUserLibrary      WorkerUserFolder = "library"
	WorkerUserUpload       WorkerUserFolder = "upload"
	WorkerUserProfile      WorkerUserFolder = "profile"
	WorkerUserThumbnails   WorkerUserFolder = "thumbs"
	WorkerUserEncodedVideo WorkerUserFolder = "encoded-video"
)

// WorkerUserDirectories 只接受数据库快照和固定目录类别，不由任务 payload 提供任意删除路径。
type WorkerUserDirectories interface {
	RemoveWorkerUserFolder(ctx context.Context, user WorkerDeletingUser, folder WorkerUserFolder) error
}

// WorkerUserDeletionEvents 沿用原 UserDelete 监听器的 on_user_delete 全客户端广播。
type WorkerUserDeletionEvents interface {
	NotifyWorkerUserDeleted(ctx context.Context, id string) error
}
