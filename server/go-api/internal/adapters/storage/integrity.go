package storage

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"os"
	"syscall"
)

// OpenIntegrityFile 在 ctx 下读取管理员报告已登记的 path，包含原服务允许的外部库文件；不接收客户端路径。
func (s *MediaFiles) OpenIntegrityFile(ctx context.Context, path string) (io.ReadSeekCloser, domain.MediaFileStat, error) {
	if e := ctx.Err(); e != nil {
		return nil, domain.MediaFileStat{}, e
	}
	file, e := os.Open(path)
	if e != nil {
		return nil, domain.MediaFileStat{}, e
	}
	stat, e := file.Stat()
	if e != nil {
		file.Close()
		return nil, domain.MediaFileStat{}, e
	}
	if !stat.Mode().IsRegular() {
		file.Close()
		return nil, domain.MediaFileStat{}, errors.New("integrity report file is not regular")
	}
	return file, domain.MediaFileStat{Size: stat.Size(), ModifiedAt: stat.ModTime()}, nil
}

// UnlinkIntegrityFile 在 ctx 下只 unlink 已重查无引用的报告 path；不递归、不删除目录、不跟随符号链接目标。
func (s *MediaFiles) UnlinkIntegrityFile(ctx context.Context, path string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	e := syscall.Unlink(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return e
}
