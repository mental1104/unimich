package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"path"
	"strings"
)

// DatabaseBackups 只管理备份文件；不执行 SQL、不触发恢复或迁移，权限由 HTTP 层校验。
type DatabaseBackups struct{ files ports.DatabaseBackupFiles }

// NewDatabaseBackups 借用 files，不接管其根目录句柄生命周期。
func NewDatabaseBackups(files ports.DatabaseBackupFiles) *DatabaseBackups {
	return &DatabaseBackups{files}
}

// List 在 ctx 下返回有效备份；文件系统错误保留为服务失败，不把不存在目录伪装为空。
func (s *DatabaseBackups) List(ctx context.Context) ([]domain.DatabaseBackup, error) {
	rows, e := s.files.ListBackups(ctx)
	if e != nil {
		return nil, fault(domain.Internal, "Failed to list database backups")
	}
	return rows, nil
}

// Upload 在 ctx 下保存客户端 name 的 POSIX basename，使用原 uploaded- 前缀；data 可为空且不解析 SQL。
func (s *DatabaseBackups) Upload(ctx context.Context, name string, data []byte) error {
	name = path.Base(name)
	if !domain.ValidBackupName(name) {
		return fault(domain.Invalid, "Invalid backup name!")
	}
	if e := s.files.WriteBackup(ctx, "uploaded-"+name, data); e != nil {
		return fault(domain.Internal, "Failed to upload database backup")
	}
	return nil
}

// Download 在 ctx 下打开精确 name；原 sendFile 把无效名称、缺失和读取失败统一映射为 404。
func (s *DatabaseBackups) Download(ctx context.Context, name string) (MediaDownload, error) {
	if !domain.ValidBackupName(name) {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	stream, stat, e := s.files.OpenBackup(ctx, name)
	if e != nil {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	kind := "application/sql"
	if strings.HasSuffix(name, ".gz") {
		kind = "application/gzip"
	}
	return MediaDownload{Stream: stream, Stat: stat, Name: name, ContentType: kind}, nil
}

// Delete 在 ctx 下先验证所有 names，再按原无事务文件删除语义执行；无效名称不会导致部分删除。
func (s *DatabaseBackups) Delete(ctx context.Context, names []string) error {
	for _, name := range names {
		if !domain.ValidBackupName(name) {
			return fault(domain.Invalid, "Invalid backup name!")
		}
	}
	if e := s.files.DeleteBackups(ctx, names); e != nil {
		return fault(domain.Internal, "Failed to delete database backup")
	}
	return nil
}
