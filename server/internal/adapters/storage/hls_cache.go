package storage

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	hlsBudget  = 10_000_000_000
	hlsReserve = 5 << 30
)

var (
	cacheUUID    = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")
	cacheVariant = regexp.MustCompile("^[0-9]{1,2}$")
	cacheBatch   = regexp.MustCompile(`^\.(batch|original)-[0-9]+$`)
	cacheFile    = regexp.MustCompile(`^(init\.mp4|playlist\.m3u8|(seg|part)_[0-9]+\.m4s)(\.tmp)?$`)
)

func cacheSession(path string) (string, bool) {
	p := strings.Split(path, "/")
	if len(p) != 4 || !cacheUUID.MatchString(p[0]) || !cacheUUID.MatchString(p[3]) || p[1] != p[3][:2] || p[2] != p[3][2:4] {
		return "", false
	}
	return p[3], true
}

// 只处理独立 HLS 根下符合现有布局的缓存。未知文件、符号链接和近期写入均保留。
func staleSession(root fs.FS, dir string, cutoff time.Time) bool {
	err := fs.WalkDir(root, dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil || info.ModTime().After(cutoff) || d.Type()&fs.ModeSymlink != 0 {
			return fs.ErrInvalid
		}
		if path == dir && d.IsDir() {
			return nil
		}
		p := strings.Split(strings.TrimPrefix(path, dir+"/"), "/")
		if cacheVariant.MatchString(p[0]) {
			if d.IsDir() && (len(p) == 1 || len(p) == 2 && cacheBatch.MatchString(p[1])) {
				return nil
			}
			if info.Mode().IsRegular() && (len(p) == 2 || len(p) == 3 && cacheBatch.MatchString(p[1])) && cacheFile.MatchString(d.Name()) {
				return nil
			}
		}
		return fs.ErrInvalid
	})
	return err == nil
}

// SweepHLSCache 在数据库会话锁内再次核对时间，避免扫描后新建的会话被误删。
func (s *WorkerHLSDirectories) SweepHLSCache(ctx context.Context, cutoff time.Time, unleased func(context.Context, string, func() error) error) (int, error) {
	if !filepath.IsAbs(s.tempDir) || filepath.Clean(s.tempDir) == "/" {
		return 0, fs.ErrInvalid
	}
	root, err := os.OpenRoot(s.tempDir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	count := 0
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !d.IsDir() || path == "." {
			return nil
		}
		depth := strings.Count(path, "/")
		if depth == 0 && !cacheUUID.MatchString(path) || depth > 0 && depth < 3 && len(d.Name()) != 2 {
			return fs.SkipDir
		}
		if depth < 3 {
			return nil
		}
		id, ok := cacheSession(path)
		if !ok || !staleSession(root.FS(), path, cutoff) {
			return fs.SkipDir
		}
		err = unleased(ctx, id, func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !staleSession(root.FS(), path, cutoff) {
				return nil
			}
			if err := root.RemoveAll(path); err != nil {
				return err
			}
			count++
			return nil
		})
		if err != nil {
			return err
		}
		return fs.SkipDir
	})
	return count, err
}

// 已缓存分片仍然可读。预留两路并发封装的临时文件空间，避免挤占普通播放。
func (s *WorkerHLSDirectories) AllowHLSBatch(ctx context.Context, original bool) bool {
	if s.tempDir == "" {
		return true
	}
	if !filepath.IsAbs(s.tempDir) || filepath.Clean(s.tempDir) == "/" {
		return false
	}
	reserve := int64(64_000_000)
	if original {
		reserve = 400_000_000
		var stat syscall.Statfs_t
		if syscall.Statfs(s.tempDir, &stat) != nil || uint64(stat.Bavail)*uint64(stat.Bsize) < hlsReserve {
			return false
		}
	}
	var used int64
	err := filepath.WalkDir(s.tempDir, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			used += info.Size()
			if used >= hlsBudget-reserve {
				return fs.ErrInvalid
			}
		}
		return nil
	})
	return err == nil
}
