package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"path/filepath"
	"strings"
)

// RestoreFromPoint 在 ctx 下按原全局同类型互斥创建真实远端恢复任务；backend 保留缺失/数组查询形状。
// id 是远端 ID，不要求本地登记；只返回受理 ID，执行受进程生命周期控制。
func (s *FutoJobs) RestoreFromPoint(ctx context.Context, id, snapshot string, backend json.RawMessage, options domain.FutoRestorePointOptions) (string, error) {
	ctx, release := s.repositories.operationContext(ctx)
	defer release()
	s.mutex.Lock()
	active := s.running != nil && s.running.row.Public.Name == "repository-restore-from-point"
	s.mutex.Unlock()
	if active {
		return "", &domain.Fault{Kind: domain.Invalid, Message: "A restore is already in progress"}
	}
	data, e := domain.FutoJSON(struct {
		RepositoryID string                         `json:"repositoryId"`
		SnapshotID   string                         `json:"snapshotId"`
		Backend      json.RawMessage                `json:"backendId,omitempty"`
		Options      domain.FutoRestorePointOptions `json:"options"`
	}{id, snapshot, backend, options})
	if e != nil {
		return "", e
	}
	row, e := s.store.QueueInactiveFutoJob(ctx, "repository-restore-from-point", id, data)
	if e != nil {
		return "", e
	}
	if row == nil {
		return "", &domain.Fault{Kind: domain.Invalid, Message: "A restore is already in progress"}
	}
	if e = s.JobQueued(ctx, row.Public); e != nil {
		return "", e
	}
	return row.Public.ID, nil
}

// runRestorePoint 在 ctx 下以远端 backend/id 恢复真实文件到原 /；日志进入 execution，不额外创建指标任务。
// 配置/数据库按原临时恢复、合并、数据库恢复、保存运行任务及重新初始化顺序执行，不以 API 重启替代。
func (s *FutoJobs) runRestorePoint(ctx context.Context, id, snapshot string, backend json.RawMessage, options domain.FutoRestorePointOptions, execution *futoJobContext) error {
	s.telemetry.RepositoryTelemetry("Running repository restore from point", map[string]any{"repositoryId": id, "snapshotId": snapshot})
	defer s.telemetry.RepositoryTelemetry("Finished repository restore from point", map[string]any{"repositoryId": id, "snapshotId": snapshot})
	var backendID string
	if e := json.Unmarshal(backend, &backendID); e != nil {
		return errors.New("Invalid restore backend")
	}
	p, e := s.remoteParameters(ctx, backendID, id)
	if e != nil {
		return e
	}
	args := []string{"restore", "--target", "/"}
	if options.Include != nil {
		for _, pattern := range *options.Include {
			args = append(args, "--include", pattern)
		}
	}
	args = append(args, snapshot)
	if _, e = s.tool.RunFutoRestic(ctx, p, args, sampledFutoLog(execution)); e != nil {
		return e
	}
	databaseRestored := false
	if options.YuccaConfig != nil && *options.YuccaConfig != "" {
		if s.restoreState == nil {
			return errors.New("Restore-point state storage is unavailable")
		}
		temporary, e := s.restoreState.TemporaryRestoreDirectory(ctx)
		if e != nil {
			return e
		}
		if _, e = s.tool.RunFutoRestic(ctx, p, []string{"restore", "--target", temporary, "--include", *options.YuccaConfig, snapshot}, sampledFutoLog(execution)); e != nil {
			return e
		}
		if e = s.restoreState.CopyRestoredState(ctx, temporary, *options.YuccaConfig); e != nil {
			return e
		}
		dump, e := s.restorePointDatabaseDump(ctx, p, snapshot)
		if e != nil {
			return e
		}
		if dump != "" {
			if s.restoreDatabase == nil || s.rebootstrap == nil {
				return errors.New("Restore-point database hooks are unavailable")
			}
			if e = s.restoreDatabase(ctx, filepath.Base(dump)); e != nil {
				return e
			}
			databaseRestored = true
			if e = s.persistRunning(ctx); e != nil {
				return e
			}
			if e = s.rebootstrap(ctx); e != nil {
				return e
			}
		}
	}
	return s.store.SetFutoRestoreAwaitingContinue(ctx, databaseRestored)
}

// restorePointDatabaseDump 在 ctx 下用真实指定快照的首项 tags 读取原钩子路径，不由本地任务账本推断。
// 缺失/空标签与原 truthy 检查相同；读取失败不转成“无需恢复数据库”。
func (s *FutoJobs) restorePointDatabaseDump(ctx context.Context, p domain.FutoResticParameters, snapshot string) (string, error) {
	rows, e := s.tool.RunFutoRestic(ctx, p, []string{"snapshots", "--no-lock", snapshot}, nil)
	if e != nil {
		return "", e
	}
	for _, raw := range rows {
		var snapshots []struct{ Tags []string }
		if json.Unmarshal(raw, &snapshots) != nil {
			continue
		}
		if len(snapshots) == 0 {
			return "", nil
		}
		const prefix = "yucca.v1.immichBackupFileName="
		for _, tag := range snapshots[0].Tags {
			if strings.HasPrefix(tag, prefix) {
				return strings.TrimPrefix(tag, prefix), nil
			}
		}
		return "", nil
	}
	return "", errors.New("Invalid restore-point snapshot metadata")
}
