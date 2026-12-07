package storage

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// OpenFutoJobLog 在 ctx 下先执行原 Stat 门禁再打开原始文件，保留绝对/相对/点文件/符号链接语义。
// support 仅替换末尾 .jsonl，原名不匹配时保持不变；目录返回单独标志，文件打开失败由下载层处理。
func (s *FutoJobLogFiles) OpenFutoJobLog(ctx context.Context, path string, support bool) (io.ReadSeekCloser, domain.MediaFileStat, bool, error) {
	if e := ctx.Err(); e != nil {
		return nil, domain.MediaFileStat{}, false, e
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.StatePath, path)
	}
	path = filepath.Clean(path)
	if support && strings.HasSuffix(path, ".jsonl") {
		path = strings.TrimSuffix(path, ".jsonl") + ".support.jsonl"
	}
	stat, e := os.Stat(path)
	if e != nil {
		return nil, domain.MediaFileStat{}, false, ports.ErrNotFound
	}
	if stat.IsDir() {
		return nil, domain.MediaFileStat{}, true, nil
	}
	file, e := os.Open(path)
	if e != nil {
		return nil, domain.MediaFileStat{}, false, e
	}
	stat, e = file.Stat()
	if e != nil {
		_ = file.Close()
		return nil, domain.MediaFileStat{}, false, e
	}
	return file, domain.MediaFileStat{Size: stat.Size(), ModifiedAt: stat.ModTime()}, false, nil
}

// FutoJobLogFiles 按原 statePath 解析日志路径；只创建任务日志，不负责原片或恢复写入。
type FutoJobLogFiles struct{ StatePath string }

// discardFutoLog 保留原无法创建日志目录时的无日志执行；没有拥有的底层资源。
type discardFutoLog struct{ io.Writer }

// Close 对无日志 writer 无副作用，满足任务生命周期统一关闭约定。
func (discardFutoLog) Close() error { return nil }

// CreateFutoJobLog 在 ctx 下创建原日志父目录和截断输出，path 可为原持久化的相对或绝对路径。
// 目录创建失败时与原版一样继续无日志运行；成功时调用者负责 Close。
func (s *FutoJobLogFiles) CreateFutoJobLog(ctx context.Context, path string) (io.WriteCloser, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.StatePath, path)
	}
	if e := os.MkdirAll(filepath.Dir(path), 0777); e != nil {
		return discardFutoLog{io.Discard}, nil
	}
	return os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0666)
}
