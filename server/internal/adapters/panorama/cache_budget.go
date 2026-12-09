package panorama

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var cachedMP4 = regexp.MustCompile(`^[a-f0-9]{64}(\.[a-f0-9-]+\.partial)?\.mp4$`)
var cachedHLS = regexp.MustCompile(`^[a-f0-9]{64}\.hls$`)
var committedManifest = regexp.MustCompile(`^\.manifest-\d+$`)

// reserve 在原共享render.lock持锁期间回收七天未访问的派生缓存和中断MP4半成品。
// ctx取消停止后续回收；只识别固定缓存名，不删除其他目录；保留总预算20GiB与最低可用2GiB。
func reserve(ctx context.Context, root string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	entries, e := os.ReadDir(root)
	if e != nil {
		return e
	}
	var retained int64
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	for _, entry := range entries {
		if e := ctx.Err(); e != nil {
			return e
		}
		name := entry.Name()
		file := filepath.Join(root, name)
		if entry.Type().IsRegular() && cachedMP4.MatchString(name) {
			info, e := os.Stat(file)
			if e != nil {
				return e
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				return errors.New("cache stat unavailable")
			}
			access := time.Unix(stat.Atim.Sec, stat.Atim.Nsec)
			if strings.Contains(name, ".partial.") || access.Before(cutoff) {
				if e = os.Remove(file); e != nil {
					return e
				}
			} else {
				retained += info.Size()
			}
			continue
		}
		if !entry.IsDir() || !cachedHLS.MatchString(name) {
			continue
		}
		access, e := os.Stat(filepath.Join(file, ".access"))
		if e != nil {
			access, e = os.Stat(file)
		}
		if e != nil {
			return e
		}
		if access.ModTime().Before(cutoff) {
			if e = os.RemoveAll(file); e != nil {
				return e
			}
			continue
		}
		children, e := os.ReadDir(file)
		if e != nil {
			return e
		}
		for _, child := range children {
			if e := ctx.Err(); e != nil {
				return e
			}
			p := filepath.Join(file, child.Name())
			if child.IsDir() && committedManifest.MatchString(child.Name()) {
				names, e := os.ReadDir(p)
				if e != nil {
					return e
				}
				for _, name := range names {
					info, e := os.Stat(filepath.Join(p, name.Name()))
					if e != nil {
						return e
					}
					retained += info.Size()
				}
				continue
			}
			if !child.Type().IsRegular() {
				continue
			}
			info, e := os.Stat(p)
			if e != nil {
				return e
			}
			retained += info.Size()
		}
	}
	var disk syscall.Statfs_t
	if e = syscall.Statfs(root, &disk); e != nil {
		return e
	}
	if float64(disk.Bavail)*float64(disk.Bsize) < 2*1024*1024*1024 || retained > 20*1024*1024*1024 {
		return errors.New("Preview storage full")
	}
	return nil
}

// writeAtomic 以原0600临时JSON及原子rename发布单条状态，调用者只提供本功能固定路径。
// 写入失败不覆盖旧状态，ctx取消不开始新的发布；原片永远不作为file输入。
func writeAtomic(ctx context.Context, file string, value any) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	raw, e := marshalState(value)
	if e != nil {
		return e
	}
	temporary := file + "." + newStateID() + ".tmp"
	if e = os.WriteFile(temporary, raw, 0600); e != nil {
		return e
	}
	return os.Rename(temporary, file)
}
