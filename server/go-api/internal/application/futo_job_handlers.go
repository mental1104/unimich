package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"path/filepath"
	"strings"
	"time"
)

// jobParameters 在 ctx 下读取真实本地登记和后端、端点及原 HKDF 密码；秘密只传给工具。
// Yucca使用原生代理及限速；S3保持原端点规则，并由Restic从白名单HOME读取已有凭据文件。
func (s *FutoJobs) jobParameters(ctx context.Context, id string) (domain.FutoRepositoryRecord, domain.FutoResticParameters, error) {
	row, e := s.repositories.store.FutoRepository(ctx, id)
	if e != nil {
		return domain.FutoRepositoryRecord{}, domain.FutoResticParameters{}, e
	}
	if row == nil {
		return domain.FutoRepositoryRecord{}, domain.FutoResticParameters{}, &domain.Fault{Kind: domain.Missing, Message: "Repository not found locally"}
	}
	config, e := s.repositories.backendByID(ctx, row.BackendID)
	if e != nil {
		return *row, domain.FutoResticParameters{}, e
	}
	endpoint, e := s.repositories.backend.RepositoryEndpoint(ctx, config, row.RemoteID)
	if e != nil {
		return *row, domain.FutoResticParameters{}, e
	}
	password, e := s.repositories.derivedPassword(ctx, row.RemoteID)
	return *row, domain.FutoResticParameters{Endpoint: endpoint, Password: password, Placement: row.FutoPlacement}, e
}

// runHandler 根据实际原任务类型执行已迁移处理器；类型受 SQL 队首领取门禁控制，不生成占位成功。
func (s *FutoJobs) runHandler(ctx context.Context, row domain.FutoJobRecord, execution *futoJobContext) error {
	var data struct {
		RepositoryID string                    `json:"repositoryId"`
		SnapshotID   string                    `json:"snapshotId"`
		Options      domain.FutoRestoreOptions `json:"options"`
	}
	if e := json.Unmarshal(row.Data, &data); e != nil {
		return e
	}
	if row.Public.Name == "repository-restore-from-point" {
		var point struct {
			Backend json.RawMessage                `json:"backendId"`
			Options domain.FutoRestorePointOptions `json:"options"`
		}
		if e := json.Unmarshal(row.Data, &point); e != nil {
			return e
		}
		return s.runRestorePoint(ctx, data.RepositoryID, data.SnapshotID, point.Backend, point.Options, execution)
	}
	switch row.Public.Name {
	case "repository-backup":
		return s.runBackup(ctx, data.RepositoryID, execution)
	case "repository-prune":
		return s.runPrune(ctx, data.RepositoryID, execution)
	case "repository-snapshot-forget":
		return s.runForget(ctx, data.RepositoryID, data.SnapshotID)
	case "repository-restore":
		return s.runRestore(ctx, data.RepositoryID, data.SnapshotID, data.Options, execution)
	case "repository-sync-metrics":
		_, p, e := s.jobParameters(ctx, data.RepositoryID)
		if e != nil {
			return e
		}
		_ = s.readMetrics(ctx, data.RepositoryID, p)
		return ctx.Err()
	default:
		return errors.New("Backup job handler is not migrated")
	}
}

// saveMetrics 在 ctx 下保存实际统计并广播原 RepositoryUpdate；日志/命令失败不能凭空增加大小。
func (s *FutoJobs) saveMetrics(ctx context.Context, id string, patch domain.FutoMetricPatch) error {
	metric, e := s.store.SaveFutoJobMetrics(ctx, id, patch)
	if e != nil {
		return e
	}
	raw, e := domain.FutoJSON(struct {
		Metrics json.RawMessage `json:"metrics"`
	}{metric})
	if e != nil {
		return e
	}
	return s.events.RepositoryEvent(ctx, "RepositoryUpdate", id, raw)
}

// readMetrics 在 ctx 下执行真实 raw-data stats，统计失败与原版一样不覆盖已有大小。
func (s *FutoJobs) readMetrics(ctx context.Context, id string, p domain.FutoResticParameters) error {
	rows, e := s.tool.RunFutoRestic(ctx, p, []string{"stats", "--mode", "raw-data"}, nil)
	if e != nil {
		return e
	}
	for _, raw := range rows {
		var data struct {
			Size *int64 `json:"total_size"`
		}
		if json.Unmarshal(raw, &data) == nil && data.Size != nil {
			return s.saveMetrics(ctx, id, domain.FutoMetricPatch{Size: data.Size})
		}
	}
	return nil
}

// previousSnapshot 仅在真实工具确认旧 summary 指向的快照仍存在时使用显式 parent；失败回退原按 paths 选择。
func (s *FutoJobs) previousSnapshot(ctx context.Context, id string, p domain.FutoResticParameters) (*string, *int64) {
	jobs, e := s.store.FutoJobs(ctx, id)
	if e != nil {
		return nil, nil
	}
	for _, job := range jobs {
		if job.Public.Name != "repository-backup" || len(job.Public.Outcome) == 0 {
			continue
		}
		var outcome domain.FutoJobOutcome
		if json.Unmarshal(job.Public.Outcome, &outcome) != nil || outcome.Summary == nil || outcome.Summary.SnapshotID == nil || *outcome.Summary.SnapshotID == "" {
			continue
		}
		wanted := outcome.Summary.SnapshotID
		rows, e := s.tool.RunFutoRestic(ctx, p, []string{"snapshots", "--no-lock", *wanted}, nil)
		if e != nil {
			return nil, nil
		}
		for _, raw := range rows {
			var snapshots []struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &snapshots) == nil {
				for _, snapshot := range snapshots {
					if snapshot.ID == *wanted {
						return wanted, outcome.Summary.TotalBytesProcessed
					}
				}
			}
		}
		return nil, nil
	}
	return nil, nil
}

// runBackup 在 ctx 下执行真实本地备份、原数据库导出/清理钩子及外部库排除，再登记原后续任务。
// 只有工具实际 summary 才可完成任务，读取警告保留真实退出码；不以写一条 snapshot ID 冒充备份。
func (s *FutoJobs) runBackup(ctx context.Context, id string, execution *futoJobContext) error {
	s.telemetry.RepositoryTelemetry("Running backup", map[string]any{"repositoryId": id})
	row, p, e := s.jobParameters(ctx, id)
	if e != nil {
		return e
	}
	paths, e := s.repositories.store.FutoLocalRepositoryPaths(ctx, id)
	if e != nil {
		return e
	}
	if len(paths) == 0 {
		return errors.New("Missing configuration paths")
	}
	started := time.Now()
	var operationError error
	pruneQueued := false
	integration, e := s.integrations.store.FutoImmichIntegration(ctx)
	if e != nil {
		return e
	}
	needsDump := integration != nil && integration.ID == id
	for _, path := range paths {
		base, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(base, s.statePath)
		if err == nil && !strings.HasPrefix(relative, "..") {
			needsDump = true
		}
	}
	exclusions, e := s.backupExclusions(ctx, id, integration)
	if e != nil {
		return e
	}
	warnings := []error{}
	tags := []string{}
	if needsDump && s.databaseDumps != nil {
		s.telemetry.RepositoryTelemetry("Creating database backup", map[string]any{"repositoryId": id})
		file, err := s.databaseDumps.Dump(ctx)
		if err != nil {
			warnings = append(warnings, fmt.Errorf("Database dump failed: Error: %v", err))
			s.telemetry.RepositoryTelemetry("Failed to create database backup", map[string]any{"repositoryId": id})
		} else {
			tags = append(tags, "yucca.v1.immichBackupFileName="+file)
			s.telemetry.RepositoryTelemetry("Created database backup", map[string]any{"repositoryId": id})
		}
	}
	_, operationError = s.tool.RunFutoRestic(ctx, p, []string{"unlock", "--remove-all"}, nil)
	if operationError == nil {
		parent, total := s.previousSnapshot(ctx, id, p)
		execution.Expected(total)
		args := []string{"backup", "--group-by", "paths", "--walk-concurrency", "64", "--exclude-caches"}
		for _, tag := range tags {
			args = append(args, "--tag", tag)
		}
		args = append(args, exclusions...)
		if parent != nil {
			args = append(args, "--parent", *parent)
		}
		if total != nil && *total > 0 {
			args = append(args, "--no-scan")
		}
		args = append(args, paths...)
		_, operationError = s.tool.RunFutoRestic(ctx, p, args, sampledFutoLog(execution))
		var exited *domain.FutoResticExit
		if errors.As(operationError, &exited) && exited.Code == 3 {
			warnings = append(warnings, operationError)
			operationError = nil
		}
		if operationError == nil {
			outcome, _ := execution.Snapshot()
			var value domain.FutoJobOutcome
			_ = json.Unmarshal(outcome, &value)
			if value.Summary == nil {
				operationError = errors.New("Backup command returned no summary")
			}
		}
		if operationError == nil && needsDump && s.databaseDumps != nil {
			if err := s.cleanupDatabaseDumps(ctx); err != nil {
				warnings = append(warnings, fmt.Errorf("Database backup cleanup failed: Error: %v", err))
				s.telemetry.RepositoryTelemetry("Failed to clean up database backups", map[string]any{"repositoryId": id})
			}
		}
		if operationError == nil && len(warnings) == 0 && len(row.RetentionPolicy) > 0 && !bytes.Equal(bytes.TrimSpace(row.RetentionPolicy), []byte("null")) {
			_, operationError = s.queue(ctx, "repository-prune", id)
			pruneQueued = operationError == nil
		}
	}
	if operationError == nil && len(warnings) > 0 {
		operationError = &domain.FutoWarnings{Items: warnings}
	}
	// 原备份结束统计和后续同步独立于主命令成功；失败不把原任务结果覆盖为另一个错误。
	status := "complete"
	if operationError != nil {
		status = "failed"
		var exited *domain.FutoResticExit
		var warning *domain.FutoWarnings
		if errors.As(operationError, &warning) || errors.As(operationError, &exited) && exited.Code == 3 {
			status = "warn"
		}
	}
	if ctx.Err() != nil {
		status = "cancelled"
	}
	finished := time.Now().UTC().Truncate(time.Millisecond)
	duration := int32(time.Since(started).Milliseconds())
	// 原结束统计不继承用户取消信号；仍须记录真实 cancelled 状态，且不得新建同步任务。
	finalize, release := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer release()
	if e = s.saveMetrics(finalize, id, domain.FutoMetricPatch{LastBackup: &finished, Status: &status, Duration: &duration}); e == nil && status != "cancelled" && !pruneQueued {
		_, _ = s.queue(finalize, "repository-sync-metrics", id)
	}
	s.telemetry.RepositoryTelemetry("Backup finished", map[string]any{"repositoryId": id, "lastBackupStatus": status})
	return operationError
}
