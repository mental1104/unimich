package storage

import (
	"context"
	"io"
	"os"
	"path/filepath"
)

// futoFailedSupportWriter 保留原写流建立后报告的文件错误，由支持会话统计丢弃；不拥有文件句柄。
type futoFailedSupportWriter struct{ failure error }

// Write 对实际文件建立失败报告原错误和零字节，不能将数据丢弃报告为成功。
func (w futoFailedSupportWriter) Write(data []byte) (int, error) { return 0, w.failure }

// Close 没有资源需要回收；最终结果由支持会话的丢弃计数表达。
func (w futoFailedSupportWriter) Close() error { return nil }

// CreateFutoSupportLog 在 ctx 下创建原父目录及支持日志；目录失败阻止支持会话，写流错误由会话计数。
func (s *FutoJobLogFiles) CreateFutoSupportLog(ctx context.Context, path string) (io.WriteCloser, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.StatePath, path)
	}
	if e := os.MkdirAll(filepath.Dir(path), 0777); e != nil {
		return nil, e
	}
	file, e := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0666)
	if e != nil {
		return futoFailedSupportWriter{e}, nil
	}
	return file, nil
}
