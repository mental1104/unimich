package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
)

// DatabaseBackupFiles 限定到媒体根下 backups；ctx 取消应中断操作，调用者关闭 OpenBackup 返回的流。
type DatabaseBackupFiles interface {
	ListBackups(ctx context.Context) ([]domain.DatabaseBackup, error)
	WriteBackup(ctx context.Context, name string, data []byte) error
	OpenBackup(ctx context.Context, name string) (io.ReadSeekCloser, domain.MediaFileStat, error)
	DeleteBackups(ctx context.Context, names []string) error
}
