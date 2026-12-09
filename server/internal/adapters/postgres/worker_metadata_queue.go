package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"iter"
	"time"
)

// WorkerMetadataQueueAssets 在ctx下流式保留原legacy/task左连接与INSV排除；hidden/locked/stack/其他owner不额外过滤。
func (s *IdentityStore) WorkerMetadataQueueAssets(ctx context.Context, force bool) iter.Seq2[ports.WorkerMetadataQueueAsset, error] {
	return func(yield func(ports.WorkerMetadataQueueAsset, error) bool) {
		query := `SELECT a.id,a.type FROM asset a LEFT JOIN asset_job_status legacy_status ON legacy_status."assetId"=a.id LEFT JOIN fork_asset_task_status task_status ON task_status."assetId"=a.id AND task_status."taskName"='metadata-extraction' WHERE a."deletedAt" IS NULL AND a."originalPath" NOT ILIKE '%.insv'`
		if !force {
			query += ` AND((task_status."assetId" IS NULL AND legacy_status."metadataExtractedAt" IS NULL)OR task_status.status IN('failed','skipped'))`
		}
		rows, err := s.pool.Query(ctx, query)
		if err != nil {
			yield(ports.WorkerMetadataQueueAsset{}, workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var asset ports.WorkerMetadataQueueAsset
			if err := rows.Scan(&asset.ID, &asset.Type); err != nil {
				yield(ports.WorkerMetadataQueueAsset{}, workerStoreFailure(err))
				return
			}
			if !yield(asset, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(ports.WorkerMetadataQueueAsset{}, workerStoreFailure(err))
		}
	}
}

// QueueWorkerMetadataTasks 在ctx下按ids首次出现顺序去重，再提交原force/非force账本返回真正接受的ID。
func (s *IdentityStore) QueueWorkerMetadataTasks(ctx context.Context, ids []string, force bool, now time.Time) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	unique := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	rows, err := s.queries.QueueWorkerMetadataTasks(ctx, sqlcgen.QueueWorkerMetadataTasksParams{Ids: unique, Force: force, Now: now})
	return rows, workerStoreFailure(err)
}

// FailWorkerMetadataTask 在ctx下复用metadata阶段特殊失败语义，不把最终失败标成普通重试queued。
func (s *IdentityStore) FailWorkerMetadataTask(ctx context.Context, id string, cause error) error {
	return s.FailWorkerTask(ctx, domain.WorkerTaskRef{AssetID: id, Stage: "metadata-extraction"}, cause, false)
}
