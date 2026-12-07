package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// DownloadLog 在 ctx 下只读取持久化任务行；不使用运行内存回退，避免已删除账本仍能下载内部日志。
// support 选择原详细支持文件。目录通过第二个返回值交给原 HTTP 路由 NotFound 语义，成功流由传输层关闭。
func (s *FutoJobs) DownloadLog(ctx context.Context, id string, support bool) (MediaDownload, bool, error) {
	row, e := s.store.FutoJob(ctx, id)
	if e != nil {
		return MediaDownload{}, false, e
	}
	if row == nil {
		return MediaDownload{}, false, &domain.Fault{Kind: domain.Missing, Message: "Job not found"}
	}
	stream, stat, directory, e := s.logs.OpenFutoJobLog(ctx, row.LogPath, support)
	if errors.Is(e, ports.ErrNotFound) {
		return MediaDownload{}, false, &domain.Fault{Kind: domain.Missing, Message: "Log file not found"}
	}
	if e != nil {
		return MediaDownload{}, false, &domain.Fault{Kind: domain.Internal, Message: "Internal server error"}
	}
	name := id + ".jsonl"
	if support {
		name = id + ".support.jsonl"
	}
	return MediaDownload{Stream: stream, Stat: stat, Name: name, ContentType: "application/jsonl"}, directory, nil
}
