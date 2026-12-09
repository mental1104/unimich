package futostate

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
)

// importLegacySQLite 在ctx下升级并读取当前path旧文件，完整准备后单事务提交PG；调用者成功后才归档。
// path只能是当前state.sqlite3；任何错误关闭SQLite，不输出凭据或部分导入结果。
func (s *State) importLegacySQLite(ctx context.Context, path string) error {
	db, err := openLegacySQLite(ctx, path)
	if err != nil {
		return err
	}
	data, err := readLegacyData(ctx, db)
	if err != nil {
		_ = db.Close()
		return err
	}
	plan, err := prepareLegacyImport(data)
	closeError := db.Close()
	if err != nil {
		return err
	}
	if closeError != nil {
		return errors.New("legacy SQLite close failed")
	}
	return s.commitLegacyImport(ctx, plan)
}

// commitLegacyImport 原子写入完整plan；ctx取消/约束/JSON失败均回滚，已有配置不重复导入。
// 事务锁只串行本地初始化，不代替整个模块锁或归档文件步骤；不返回旧文件内容。
func (s *State) commitLegacyImport(ctx context.Context, plan legacyImportPlan) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errors.New("legacy backup import transaction failed")
	}
	defer func() { cleanup, cancel := cleanupContext(); defer cancel(); _ = tx.Rollback(cleanup) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('futo_backups_legacy_import'))`); err != nil {
		return errors.New("legacy backup import lock failed")
	}
	var existing bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM futo_backups_config)`).Scan(&existing); err != nil {
		return errors.New("legacy backup import state check failed")
	}
	if existing {
		return tx.Commit(ctx)
	}
	if err = writeLegacyImport(ctx, tx, plan); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return errors.New("legacy backup import commit failed")
	}
	return nil
}

// writeLegacyImport 在调用者的tx内按原依赖顺序执行固定插入，所有载荷和标识均绑定参数。
// 本方法不提交或回滚；错误只标识阶段，不包含凭据、配置值或任务正文。
func writeLegacyImport(ctx context.Context, tx pgx.Tx, plan legacyImportPlan) error {
	for _, r := range plan.config {
		if _, e := tx.Exec(ctx, `INSERT INTO futo_backups_config(key,value)VALUES($1::text::futo_backups_configuration_key_enum,$2::jsonb)`, r.key, r.value); e != nil {
			return errors.New("legacy backup config import failed")
		}
	}
	for _, r := range plan.backends {
		if _, e := tx.Exec(ctx, `INSERT INTO futo_backups_backends(id,configuration)VALUES($1::text::uuid,$2::jsonb)`, r.id, r.configuration); e != nil {
			return errors.New("legacy backup backend import failed")
		}
	}
	for _, r := range plan.repositories {
		if _, e := tx.Exec(ctx, `INSERT INTO futo_backups_repositories(id,"backendId","remoteId","retentionPolicy","siteCode","storageClusterCode")VALUES($1::text::uuid,$2::text::uuid,$3,$4::jsonb,$5,$6)`, r.id, r.source.backendID, r.source.remoteID, r.retention, r.source.site, r.source.cluster); e != nil {
			return errors.New("legacy backup repository import failed")
		}
	}
	for _, r := range plan.schedules {
		if _, e := tx.Exec(ctx, `INSERT INTO futo_backups_schedule(id,name,cron,paused,"ordering","lastRun","lastFinished")VALUES($1::text::uuid,$2,$3,$4,$5::text[]::uuid[],$6::text::timestamptz,$7::text::timestamptz)`, r.id, r.name, r.cron, r.paused, r.ordering, r.lastRun, r.lastFinished); e != nil {
			return errors.New("legacy backup schedule import failed")
		}
	}
	for _, r := range plan.paths {
		if _, e := tx.Exec(ctx, `INSERT INTO futo_backups_repository_path("repositoryId",path)VALUES($1::text::uuid,$2)`, r.repositoryID, r.path); e != nil {
			return errors.New("legacy backup path import failed")
		}
	}
	for _, r := range plan.links {
		if _, e := tx.Exec(ctx, `INSERT INTO futo_backups_repository_schedule("repositoryId","scheduleId")VALUES($1::text::uuid,$2::text::uuid)`, r.repositoryID, r.scheduleID); e != nil {
			return errors.New("legacy backup schedule link import failed")
		}
	}
	for _, r := range plan.integrations {
		if _, e := tx.Exec(ctx, `INSERT INTO futo_backups_integrations_immich_config("repositoryId","scheduleId",configuration)VALUES($1::text::uuid,$2::text::uuid,$3::jsonb)`, r.repositoryID, r.scheduleID, r.configuration); e != nil {
			return errors.New("legacy backup integration import failed")
		}
	}
	for _, r := range plan.metrics {
		if _, e := tx.Exec(ctx, `INSERT INTO futo_backups_local_metrics("repositoryId","sizeBytes","lastBackupDuration","lastBackup","lastBackupStatus")VALUES($1::text::uuid,$2::text::bigint,$3::text::integer,$4::text::timestamptz,$5::text::futo_backups_last_backup_status_enum)`, r.repositoryID, legacySQLNumber(r.source.size), legacySQLNumber(r.source.duration), r.source.lastBackup, r.source.status); e != nil {
			return errors.New("legacy backup metric import failed")
		}
	}
	// 保持原行顺序和单事务；逐行绑定不会构造任意列或超过PG单次参数上限。
	for _, r := range plan.jobs {
		if _, e := tx.Exec(ctx, `INSERT INTO futo_backups_jobs(id,name,"repositoryId",status,"logFilePath",data,outcome,"queuedAt",start,"end")VALUES($1::text::uuid,$2::text::futo_backups_job_name_enum,$3,$4::text::futo_backups_job_status_enum,$5,$6::jsonb,$7::jsonb,$8::text::timestamptz,$9::text::timestamptz,$10::text::timestamptz)`, r.id, r.source.name, r.repositoryID, r.source.status, r.source.logPath, r.data, r.outcome, r.queued, legacyDateOrNull(r.source.start), legacyDateOrNull(r.source.end)); e != nil {
			return errors.New("legacy backup job import failed")
		}
	}
	return nil
}
