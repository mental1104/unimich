package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// ResolveWorkerContentOriginal 在 ctx 下把已登记 path 的精确内容版本复制到任务私有文件。
// 不修改逻辑路径或共享对象；非内容资产仍用原路径。cleanup 只回收本次目录，错误时自动清理。
func (s *MediaFiles) ResolveWorkerContentOriginal(ctx context.Context, path string) (string, func() error, error) {
	noop := func() error { return nil }
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if s.content == nil {
		return path, noop, nil
	}
	version, err := s.content.ContentForPath(ctx, path)
	if err != nil {
		return "", nil, err
	}
	if version == nil {
		return path, noop, nil
	}
	stream, err := s.objects.OpenVersion(ctx, version.Binding.Object, version.Binding.Evidence)
	if err != nil {
		return "", nil, err
	}
	defer stream.Close()
	directory, err := os.MkdirTemp("", "unimich-worker-original-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() error { return os.RemoveAll(directory) }
	target := filepath.Join(directory, "original"+filepath.Ext(path))
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		_ = cleanup()
		return "", nil, err
	}
	size, copyErr := io.Copy(output, &contentCopyReader{ctx: ctx, reader: stream})
	err = errors.Join(copyErr, output.Close(), ctx.Err())
	if err == nil && size != version.Binding.Evidence.Size {
		err = errors.New("Worker content version size mismatch")
	}
	if err == nil {
		err = os.Chtimes(target, version.ModifiedAt, version.ModifiedAt)
	}
	if err != nil {
		_ = cleanup()
		return "", nil, err
	}
	return target, cleanup, nil
}
