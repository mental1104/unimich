package storage

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"os"
	"path/filepath"
)

// FutoFilesystemFiles 只实现管理员目录枚举；不复用普通媒体 os.Root 的沙箱，因为原接口可浏览任意进程可读目录。
type FutoFilesystemFiles struct{}

// FutoFileListing 在 ctx 下执行真实 readdir/stat，跟随符号链接；只有单项 stat 错误允许省略。
// path 原样回显；items 解析为绝对路径，不打开文件内容，不创建或删除目录。
func (*FutoFilesystemFiles) FutoFileListing(ctx context.Context, path string) (domain.FutoFilesystemListing, error) {
	out := domain.FutoFilesystemListing{Parent: domain.FutoParent(path), Path: path, Items: []domain.FutoFilesystemItem{}}
	if e := ctx.Err(); e != nil {
		return out, e
	}
	rows, e := os.ReadDir(path)
	if e != nil {
		return out, e
	}
	for _, row := range rows {
		if e := ctx.Err(); e != nil {
			return out, e
		}
		// Node 默认 UTF-8 解码目录项；损坏名称不借原始字节读取，而交由同样的解析路径进行 stat。
		name := string([]rune(row.Name()))
		absolute, e := filepath.Abs(filepath.Join(path, name))
		if e != nil {
			continue
		}
		info, e := os.Stat(absolute)
		if e != nil {
			continue
		}
		out.Items = append(out.Items, domain.FutoFilesystemItem{Path: absolute, IsDirectory: info.IsDir()})
	}
	return out, nil
}
