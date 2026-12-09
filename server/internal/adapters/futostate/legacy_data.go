package futostate

import (
	"context"
	"database/sql"
	"errors"
)

// legacyConfigRow 保留旧配置的NULL和值；导入器只映射原版明确列出的配置键。
type legacyConfigRow struct {
	key   sql.NullString
	value sql.NullString
}

// legacyBackendRow 是旧后端的持久化形状，configuration仍为不透明JSON文本。
type legacyBackendRow struct {
	id, configuration sql.NullString
}

// legacyRepositoryRow 保留原远端身份和放置字段；只有本地id可在导入时转换UUID。
type legacyRepositoryRow struct {
	id, backendID                      sql.NullString
	remoteID, retention, site, cluster sql.NullString
}

// legacyPathRow 指向旧本地仓库id；路径不清理、不改成当前数据卷位置。
type legacyPathRow struct {
	id, path sql.NullString
}

// legacyScheduleRow 保留旧布尔数值及JSON排序；日期保持原文本交给PG解析。
type legacyScheduleRow struct {
	id                                          sql.NullString
	name, cron, ordering, lastRun, lastFinished sql.NullString
	paused                                      sql.NullInt64
}

// legacyLinkRow 是原复合关联，不保留引用已过滤仓库或缺失计划的孤立记录。
type legacyLinkRow struct{ repository, schedule sql.NullString }

// legacyIntegrationRow 保留旧计划选择和Immich JSON，缺计划时按原规则补建暂停计划。
type legacyIntegrationRow struct {
	id                      sql.NullString
	schedule, configuration sql.NullString
}

// legacyMetricRow 读取SQLite数字为原JS Number精度，保留NULL和失败状态。
type legacyMetricRow struct {
	id                 sql.NullString
	size, duration     sql.NullFloat64
	lastBackup, status sql.NullString
}

// legacyJobRow 保留原任务历史；JSON和日期直到PG事务前才解释，避免提前改变失败边界。
type legacyJobRow struct {
	id                                  sql.NullString
	name, repositoryID, status, logPath string
	data, outcome, queued, start, end   sql.NullString
}

// legacyData 是完成旧SQLite迁移后的固定九类原数据，不是可扩展表导入器。
type legacyData struct {
	config       []legacyConfigRow
	backends     []legacyBackendRow
	repositories []legacyRepositoryRow
	paths        []legacyPathRow
	schedules    []legacyScheduleRow
	links        []legacyLinkRow
	integrations []legacyIntegrationRow
	metrics      []legacyMetricRow
	jobs         []legacyJobRow
}

// readLegacyRows 在ctx下读取query固定投影，scan只解码该投影；返回完整原行或错误，不跳过损坏行。
// db属于当前旧文件；所有调用点的query均为本文件静态常量，不接受用户表名/SQL。
func readLegacyRows[T any](ctx context.Context, db *sql.DB, query string, scan func(*sql.Rows) (T, error)) ([]T, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, errors.New("legacy SQLite data query failed")
	}
	defer rows.Close()
	var result []T
	for rows.Next() {
		value, e := scan(rows)
		if e != nil {
			return nil, errors.New("legacy SQLite data row invalid")
		}
		result = append(result, value)
	}
	if rows.Err() != nil {
		return nil, errors.New("legacy SQLite data read failed")
	}
	return result, nil
}

// readLegacyData 在ctx下按原importFrom读取九张表，保留原行顺序；日期CAST阻止驱动替换旧文本。
// 任一表缺失/字段损坏则失败，调用者不能用部分数据建立新备份身份。
func readLegacyData(ctx context.Context, db *sql.DB) (legacyData, error) {
	var data legacyData
	var err error
	data.config, err = readLegacyRows(ctx, db, `SELECT key,value FROM config`, func(rows *sql.Rows) (legacyConfigRow, error) {
		var v legacyConfigRow
		e := rows.Scan(&v.key, &v.value)
		return v, e
	})
	if err != nil {
		return data, err
	}
	data.backends, err = readLegacyRows(ctx, db, `SELECT id,configuration FROM backends`, func(rows *sql.Rows) (legacyBackendRow, error) {
		var v legacyBackendRow
		e := rows.Scan(&v.id, &v.configuration)
		return v, e
	})
	if err != nil {
		return data, err
	}
	data.repositories, err = readLegacyRows(ctx, db, `SELECT id,backendId,remoteId,retentionPolicy,siteCode,storageClusterCode FROM repositories`, func(rows *sql.Rows) (legacyRepositoryRow, error) {
		var v legacyRepositoryRow
		e := rows.Scan(&v.id, &v.backendID, &v.remoteID, &v.retention, &v.site, &v.cluster)
		return v, e
	})
	if err != nil {
		return data, err
	}
	data.paths, err = readLegacyRows(ctx, db, `SELECT id,path FROM repositoryPaths`, func(rows *sql.Rows) (legacyPathRow, error) {
		var v legacyPathRow
		e := rows.Scan(&v.id, &v.path)
		return v, e
	})
	if err != nil {
		return data, err
	}
	data.schedules, err = readLegacyRows(ctx, db, `SELECT id,name,cron,"ordering",CAST(lastRun AS TEXT),CAST(lastFinished AS TEXT),CAST(paused AS INTEGER) FROM schedules`, func(rows *sql.Rows) (legacyScheduleRow, error) {
		var v legacyScheduleRow
		e := rows.Scan(&v.id, &v.name, &v.cron, &v.ordering, &v.lastRun, &v.lastFinished, &v.paused)
		return v, e
	})
	if err != nil {
		return data, err
	}
	data.links, err = readLegacyRows(ctx, db, `SELECT repository,schedule FROM repositorySchedules`, func(rows *sql.Rows) (legacyLinkRow, error) {
		var v legacyLinkRow
		e := rows.Scan(&v.repository, &v.schedule)
		return v, e
	})
	if err != nil {
		return data, err
	}
	data.integrations, err = readLegacyRows(ctx, db, `SELECT id,scheduleId,configuration FROM repositoryIntegrationImmich`, func(rows *sql.Rows) (legacyIntegrationRow, error) {
		var v legacyIntegrationRow
		e := rows.Scan(&v.id, &v.schedule, &v.configuration)
		return v, e
	})
	if err != nil {
		return data, err
	}
	data.metrics, err = readLegacyRows(ctx, db, `SELECT id,sizeBytes,lastBackupDuration,CAST(lastBackup AS TEXT),lastBackupStatus FROM repositoryLocalMetrics`, func(rows *sql.Rows) (legacyMetricRow, error) {
		var v legacyMetricRow
		e := rows.Scan(&v.id, &v.size, &v.duration, &v.lastBackup, &v.status)
		return v, e
	})
	if err != nil {
		return data, err
	}
	data.jobs, err = readLegacyRows(ctx, db, `SELECT id,name,repositoryId,status,logFilePath,data,outcome,CAST(queuedAt AS TEXT),CAST(start AS TEXT),CAST("end" AS TEXT) FROM jobs`, func(rows *sql.Rows) (legacyJobRow, error) {
		var v legacyJobRow
		e := rows.Scan(&v.id, &v.name, &v.repositoryID, &v.status, &v.logPath, &v.data, &v.outcome, &v.queued, &v.start, &v.end)
		return v, e
	})
	return data, err
}
