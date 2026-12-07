package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// Prune 在 ctx 下校验本地 id 的真实保留策略，再入队；缺失仓库/策略分别返回原 404/400，不预删任何快照。
func (s *FutoJobs) Prune(ctx context.Context, id string) (string, error) {
	ctx, release := s.repositories.operationContext(ctx)
	defer release()
	row, e := s.repositories.store.FutoRepository(ctx, id)
	if e != nil {
		return "", e
	}
	if row == nil {
		return "", &domain.Fault{Kind: domain.Missing, Message: "Repository not found locally"}
	}
	if len(row.RetentionPolicy) == 0 || bytes.Equal(bytes.TrimSpace(row.RetentionPolicy), []byte("null")) {
		return "", &domain.Fault{Kind: domain.Invalid, Message: "No retention policy configured for this repository"}
	}
	return s.queue(ctx, "repository-prune", id)
}

// Forget 在 ctx 下将 id/snapshot 原字符串入队并等待真实终态；不先校验存在性，保留原异步任务错误。
// 已受理工作脱离 HTTP 断开而受进程生命周期控制；返回 nil 才表示实际删除任务成功。
func (s *FutoJobs) Forget(ctx context.Context, id, snapshot string) error {
	ctx, release := s.repositories.operationContext(ctx)
	defer release()
	data, _ := domain.FutoJSON(struct {
		RepositoryID string `json:"repositoryId"`
		SnapshotID   string `json:"snapshotId"`
	}{id, snapshot})
	row, e := s.store.QueueFutoJob(ctx, "repository-snapshot-forget", id, data)
	if e != nil {
		return e
	}
	result := make(chan error, 1)
	// 先登记等待者再发 JobCreate，避免快速工具完成时丢失原异常和终态通知。
	s.mutex.Lock()
	s.waiters[row.Public.ID] = result
	s.mutex.Unlock()
	defer func() { s.mutex.Lock(); delete(s.waiters, row.Public.ID); s.mutex.Unlock() }()
	if e = s.JobQueued(ctx, row.Public); e != nil {
		return e
	}
	select {
	case e = <-result:
		return e
	case <-ctx.Done():
		return ctx.Err()
	}
}

// settleWaiter 将 id 的真实终态错误 e 交给已登记等待者；没有等待者时不缓存，持久事实仍在原表。
func (s *FutoJobs) settleWaiter(id string, e error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if result := s.waiters[id]; result != nil {
		select {
		case result <- e:
		default:
		}
	}
}

// Snapshots 在 ctx 下读取 id 的实际加密仓库；按原 wrapper 字段投影并转换公开时间精度和 summary 名称。
// 返回空列表表示工具确实没有快照；工具或解析失败直接返回错误，不能改成空成功。
func (s *FutoJobs) Snapshots(ctx context.Context, id string) ([]json.RawMessage, error) {
	_, parameters, e := s.jobParameters(ctx, id)
	if e != nil {
		return nil, e
	}
	return s.snapshotsForParameters(ctx, parameters)
}

// snapshotsForParameters 在 ctx 下使用只驻内存的 parameters 读取实际快照，返回原 wrapper 的公开投影。
// 本地登记和远端导入共用同一解析规则；参数中的密码不得进入日志或响应。
func (s *FutoJobs) snapshotsForParameters(ctx context.Context, parameters domain.FutoResticParameters) ([]json.RawMessage, error) {
	rows, e := s.tool.RunFutoRestic(ctx, parameters, []string{"snapshots", "--no-lock"}, nil)
	if e != nil {
		return nil, e
	}
	out := []json.RawMessage{}
	parsedList := false
	for _, raw := range rows {
		var snapshots []map[string]json.RawMessage
		if json.Unmarshal(raw, &snapshots) != nil {
			continue
		}
		parsedList = true
		for _, snapshot := range snapshots {
			// 原 wrapper 的 Zod object 会剔除未声明字段，不能把工具新增字段直接泄露成 API 契约。
			allowed := map[string]bool{}
			for _, key := range []string{"time", "parent", "tree", "paths", "hostname", "username", "uid", "gid", "excludes", "tags", "program_version", "summary", "id", "short_id"} {
				allowed[key] = true
			}
			for key := range snapshot {
				if !allowed[key] {
					delete(snapshot, key)
				}
			}
			var date string
			if json.Unmarshal(snapshot["time"], &date) != nil {
				return nil, errors.New("Invalid snapshot time")
			}
			parsed, e := time.Parse(time.RFC3339Nano, date)
			if e != nil {
				return nil, e
			}
			snapshot["time"], _ = domain.FutoJSON(parsed.UTC().Format("2006-01-02T15:04:05.000Z"))
			var summary map[string]json.RawMessage
			if json.Unmarshal(snapshot["summary"], &summary) == nil && summary != nil {
				mapped := map[string]json.RawMessage{}
				for from, to := range map[string]string{"files_new": "filesNew", "files_changed": "filesChanged", "files_unmodified": "filesUnmodified", "total_files_processed": "totalFiles", "total_bytes_processed": "totalBytes", "data_added": "dataAdded"} {
					if value, ok := summary[from]; ok {
						mapped[to] = value
					}
				}
				snapshot["summary"], _ = domain.FutoJSON(mapped)
			} else {
				delete(snapshot, "summary")
			}
			value, e := domain.FutoJSON(snapshot)
			if e != nil {
				return nil, e
			}
			out = append(out, value)
		}
	}
	if !parsedList {
		return nil, errors.New("Invalid snapshots output")
	}
	return out, nil
}

// runPrune 在 ctx 下先按 id 的原策略 forget 再 prune，失败或取消后仍入队真实指标同步，随后返回原错误。
// execution接收实际分组日志；真实工具适配器按端点处理传输，并保留拓扑pack-size。
func (s *FutoJobs) runPrune(ctx context.Context, id string, execution *futoJobContext) error {
	row, p, e := s.jobParameters(ctx, id)
	if e != nil {
		return e
	}
	if len(row.RetentionPolicy) == 0 || bytes.Equal(bytes.TrimSpace(row.RetentionPolicy), []byte("null")) {
		return errors.New("No retention policy configured for this repository")
	}
	var policy map[string]json.RawMessage
	if e = json.Unmarshal(row.RetentionPolicy, &policy); e != nil {
		return e
	}
	s.telemetry.RepositoryTelemetry("Running repository prune", map[string]any{"repositoryId": id, "retentionPolicy": policy})
	_, operationError := s.tool.RunFutoRestic(ctx, p, []string{"unlock", "--remove-all"}, nil)
	if operationError == nil {
		args := []string{"forget", "--group-by", "paths"}
		// 顺序沿用原 builder，字段存在即传值；零/负数和无效 duration 仍由真实工具裁定。
		for _, option := range [][2]string{{"keepLast", "--keep-last"}, {"keepWithin", "--keep-within"}, {"keepWithinHourly", "--keep-within-hourly"}, {"keepWithinDaily", "--keep-within-daily"}, {"keepWithinWeekly", "--keep-within-weekly"}, {"keepWithinMonthly", "--keep-within-monthly"}, {"keepWithinYearly", "--keep-within-yearly"}} {
			if raw, ok := policy[option[0]]; ok {
				var value string
				if json.Unmarshal(raw, &value) != nil {
					value = string(raw)
				}
				args = append(args, option[1], value)
			}
		}
		var rows []json.RawMessage
		rows, operationError = s.tool.RunFutoRestic(ctx, p, args, nil)
		if operationError == nil {
			for _, raw := range rows {
				execution.Log(raw)
			}
			_, operationError = s.tool.RunFutoRestic(ctx, p, []string{"prune"}, nil)
		}
	}
	// 原仓库队列不受任务 AbortSignal 取消，失败也必须刷新统计；不脱离进程退出期限无限运行。
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_, e = s.queue(finish, "repository-sync-metrics", id)
	s.telemetry.RepositoryTelemetry("Finished repository prune", map[string]any{"repositoryId": id})
	if e != nil {
		return e
	}
	return operationError
}

// runForget 在 ctx 下真实 unlock/forget --prune 指定 id/snapshot；只在成功后入队指标同步。
func (s *FutoJobs) runForget(ctx context.Context, id, snapshot string) error {
	_, p, e := s.jobParameters(ctx, id)
	if e != nil {
		return e
	}
	s.telemetry.RepositoryTelemetry("Running repository snapshot forget", map[string]any{"repositoryId": id, "snapshotId": snapshot})
	if _, e = s.tool.RunFutoRestic(ctx, p, []string{"unlock", "--remove-all"}, nil); e == nil {
		_, e = s.tool.RunFutoRestic(ctx, p, []string{"forget", snapshot, "--prune"}, nil)
	}
	s.telemetry.RepositoryTelemetry("Finished repository snapshot forget", map[string]any{"repositoryId": id, "snapshotId": snapshot})
	if e != nil {
		return e
	}
	_, e = s.queue(ctx, "repository-sync-metrics", id)
	return e
}
