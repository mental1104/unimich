package storage

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"syscall"
)

// ServerDiskUsage 在 ctx 有效时按受约束句柄查询 library 所在文件系统；不跟随根目录外链接，不写文件。
func (s *MediaFiles) ServerDiskUsage(ctx context.Context) (domain.DiskUsage, error) {
	if e := ctx.Err(); e != nil {
		return domain.DiskUsage{}, e
	}
	f, e := s.root.Open("library")
	if e != nil {
		return domain.DiskUsage{}, e
	}
	defer f.Close()
	var st syscall.Statfs_t
	if e = syscall.Fstatfs(int(f.Fd()), &st); e != nil {
		return domain.DiskUsage{}, e
	}
	size := uint64(st.Frsize)
	return domain.DiskUsage{Available: st.Bavail * size, Free: st.Bfree * size, Total: st.Blocks * size}, nil
}
