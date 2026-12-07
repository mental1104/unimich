package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// sidecarDestination 将 path 限制到媒体根或已精确登记的 external 路径父目录；owned 表示调用方必须关闭返回根。
// registered 是已有原片/旁车的登记路径，新 .xmp 不能凭尚不存在的登记放开任意父目录。
func (s *MediaFiles) sidecarDestination(ctx context.Context, path, registered string) (root *os.Root, relative string, owned bool, err error) {
	relative, err = filepath.Rel(s.location, path)
	if err == nil && filepath.IsLocal(relative) {
		return s.root, relative, false, nil
	}
	if s.external == nil || !filepath.IsAbs(path) || !filepath.IsAbs(registered) {
		return nil, "", false, errors.New("copy path outside configured media")
	}
	allowed, err := s.external.RegisteredExternalMedia(ctx, registered)
	if err != nil {
		return nil, "", false, err
	}
	if !allowed {
		return nil, "", false, errors.New("copy path is not registered external media")
	}
	root, err = os.OpenRoot(filepath.Dir(path))
	return root, filepath.Base(path), true, err
}

// CopyAssetSidecar 在 ctx 下先删除 previousTarget，再读取 source 并覆盖 targetOriginal.xmp；保留原失败时的前序副作用。
// 仅复制 sidecar，不改原片；返回目标路径或真实错误。每个打开文件/额外根在返回前关闭，不保留临时进程。
func (s *MediaFiles) CopyAssetSidecar(ctx context.Context, source, targetOriginal string, previousTarget *string) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	if previousTarget != nil && *previousTarget != "" {
		root, relative, owned, e := s.sidecarDestination(ctx, *previousTarget, *previousTarget)
		if e != nil {
			return "", e
		}
		// 原 unlink 不能删除目录；os.Root.Remove 也可删除空目录，因此先按不跟随符号链接的文件类型拒绝。
		info, statError := root.Lstat(relative)
		if statError != nil {
			e = statError
		} else if info.IsDir() {
			e = errors.New("sidecar unlink target is a directory")
		} else {
			e = root.Remove(relative)
		}
		if owned {
			_ = root.Close()
		}
		if e != nil {
			return "", e
		}
	}
	input, _, e := s.OpenMedia(ctx, source)
	if e != nil {
		return "", e
	}
	defer input.Close()
	// OpenMedia 的本适配器返回真实文件；沿用 Node copyFile 的源权限，避免复制时扩大 sidecar 可读范围。
	file, ok := input.(*os.File)
	if !ok {
		return "", errors.New("copy source is not a regular file handle")
	}
	info, e := file.Stat()
	if e != nil {
		return "", e
	}
	destination := targetOriginal + ".xmp"
	root, relative, owned, e := s.sidecarDestination(ctx, destination, targetOriginal)
	if e != nil {
		return "", e
	}
	if owned {
		defer root.Close()
	}
	if filepath.Clean(source) == filepath.Clean(destination) {
		return destination, nil
	}
	output, e := root.OpenFile(relative, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if e != nil {
		return "", e
	}
	if e = output.Chmod(info.Mode().Perm()); e != nil {
		_ = output.Close()
		_ = root.Remove(relative)
		return "", e
	}
	_, copyError := io.Copy(output, input)
	closeError := output.Close()
	if copyError != nil {
		_ = root.Remove(relative)
		return "", copyError
	}
	if closeError != nil {
		return "", closeError
	}
	if e = ctx.Err(); e != nil {
		return "", e
	}
	return destination, nil
}
