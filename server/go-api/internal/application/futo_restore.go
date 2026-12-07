package application

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// Restore 在 ctx 下用原 id/snapshot/options 入队，返回真实任务 ID；不先探测仓库或把受理当成恢复成功。
// options.Target 缺失时由执行器沿用原 /，API 不擅自重写管理员指定路径；工作受进程生命周期控制。
func (s *FutoJobs) Restore(ctx context.Context, id, snapshot string, options domain.FutoRestoreOptions) (string, error) {
	ctx, release := s.repositories.operationContext(ctx)
	defer release()
	data, _ := domain.FutoJSON(struct {
		RepositoryID string                    `json:"repositoryId"`
		SnapshotID   string                    `json:"snapshotId"`
		Options      domain.FutoRestoreOptions `json:"options"`
	}{id, snapshot, options})
	row, e := s.store.QueueFutoJob(ctx, "repository-restore", id, data)
	if e != nil {
		return "", e
	}
	if e = s.JobQueued(ctx, row.Public); e != nil {
		return "", e
	}
	return row.Public.ID, nil
}

// runRestore 在 ctx 下以原 options 恢复 id/snapshot 到真实文件系统，execution 接收原采样日志。
// 工具失败直接返回；恢复不会入队仓库大小同步，也不靠进度或数据库行伪造恢复文件。
func (s *FutoJobs) runRestore(ctx context.Context, id, snapshot string, options domain.FutoRestoreOptions, execution *futoJobContext) error {
	s.telemetry.RepositoryTelemetry("Running repository snapshot restore", map[string]any{"repositoryId": id, "snapshotId": snapshot})
	_, p, e := s.jobParameters(ctx, id)
	if e != nil {
		return e
	}
	target := "/"
	if options.Target != nil {
		target = *options.Target
	}
	args := []string{"restore", "--target", target}
	if options.Include != nil {
		for _, pattern := range *options.Include {
			args = append(args, "--include", pattern)
		}
	}
	args = append(args, snapshot)
	_, e = s.tool.RunFutoRestic(ctx, p, args, sampledFutoLog(execution))
	s.telemetry.RepositoryTelemetry("Finished repository snapshot restore", map[string]any{"repositoryId": id, "snapshotId": snapshot})
	return e
}

// SnapshotListing 在 ctx 下读取 id/snapshot 内 path 的真实节点；原样回显 path，保留工具顺序且只排除节点自身。
// 返回空 items 表示工具确实没有子项，仓库/工具错误不转换成空成功；不读取或恢复文件字节。
func (s *FutoJobs) SnapshotListing(ctx context.Context, id, snapshot, path string) (domain.FutoFilesystemListing, error) {
	out := domain.FutoFilesystemListing{Parent: domain.FutoParent(path), Path: path, Items: []domain.FutoFilesystemItem{}}
	_, p, e := s.jobParameters(ctx, id)
	if e != nil {
		return out, e
	}
	rows, e := s.tool.RunFutoRestic(ctx, p, []string{"ls", "--no-lock", snapshot, path}, nil)
	if e != nil {
		return out, e
	}
	for _, raw := range rows {
		var node struct {
			Kind string `json:"message_type"`
			Path string `json:"path"`
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &node) != nil {
			continue
		}
		if node.Kind == "node" && node.Path != path {
			out.Items = append(out.Items, domain.FutoFilesystemItem{Path: node.Path, IsDirectory: node.Type == "dir"})
		}
	}
	return out, nil
}
