package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// FutoFilesystem 转发原管理员目录浏览用例；不创建目录或读取文件内容。
type FutoFilesystem struct{ files ports.FutoFilesystem }

// NewFutoFilesystem 注入文件元信息适配器 files，构造时不访问磁盘。
func NewFutoFilesystem(files ports.FutoFilesystem) *FutoFilesystem {
	return &FutoFilesystem{files: files}
}

// List 在 ctx 下读取原输入 path；空字符串仍交由文件系统报错，不替换为根目录。
func (s *FutoFilesystem) List(ctx context.Context, path string) (domain.FutoFilesystemListing, error) {
	return s.files.FutoFileListing(ctx, path)
}
