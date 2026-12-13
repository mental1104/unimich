package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"time"
)

// TimelineAuditRow 只在后台内存中携带路径，回写时同时核对任务和资产版本。
type TimelineAuditRow struct {
	ID, Path             string
	Updated, TaskUpdated time.Time
	Restore              bool
}

func (s *WorkerTimelineStore) TimelineAuditPage(ctx context.Context, after string) ([]TimelineAuditRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id,a."originalPath",a."updatedAt",t."updatedAt",a."backupChecksum" IS NOT NULL
 FROM asset a JOIN fork_asset_task_status t ON a.id=t."assetId" AND t."taskName"='timeline-date-freeze'
 WHERE a.id>$1 AND a.type='IMAGE' AND a."deletedAt" IS NULL AND NOT a."isOffline"
 AND ((t.status='skipped' AND t."errorMessage" IS NULL) OR
 (t.status='completed' AND EXISTS (SELECT 1 FROM asset_metadata m WHERE m."assetId"=a.id AND m.key='fork.timeline-date-freeze' AND m.value->>'adopted'='true' AND m.value->'plan' IS NULL)))
 ORDER BY a.id LIMIT 32`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var page []TimelineAuditRow
	for rows.Next() {
		var r TimelineAuditRow
		if err := rows.Scan(&r.ID, &r.Path, &r.Updated, &r.TaskUpdated, &r.Restore); err != nil {
			return nil, err
		}
		page = append(page, r)
	}
	return page, rows.Err()
}

// RecordTimelineAudit 不改变已写入文件和日期锁。需要完整处理的项进入原有 queued 恢复路径。
func (s *WorkerTimelineStore) RecordTimelineAudit(ctx context.Context, r TimelineAuditRow, present bool) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE fork_asset_task_status t SET
 status=CASE WHEN $5 THEN 'skipped' ELSE 'queued' END,
 "errorMessage"=CASE WHEN $5 THEN $6::text ELSE NULL END,
 generation=t.generation+CASE WHEN $5 THEN 0 ELSE 1 END,
 "queuedAt"=CASE WHEN $5 THEN t."queuedAt" ELSE now() END,
 "startedAt"=CASE WHEN $5 THEN t."startedAt" ELSE NULL END,
 "completedAt"=CASE WHEN $5 THEN now() ELSE NULL END,"updatedAt"=now()
 FROM asset a WHERE a.id=$1 AND a."originalPath"=$2 AND a."updatedAt"=$3 AND a."deletedAt" IS NULL AND NOT a."isOffline"
 AND t."assetId"=a.id AND t."taskName"='timeline-date-freeze' AND t."updatedAt"=$4 AND t.status IN('skipped','completed')`,
		r.ID, r.Path, r.Updated, r.TaskUpdated, present, string(domain.TimelineExifPresent))
	return tag.RowsAffected() == 1, err
}
