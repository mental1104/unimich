package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"iter"
	"time"
)

// WorkerOCRAssets 在 ctx 下按原无排序流选择未删除、非 hidden 资产；force=false 要求状态行且 ocrAt=NULL。
// 提前停止关闭 rows，避免整库候选进入内存；locked 不被额外排除。
func (s *IdentityStore) WorkerOCRAssets(ctx context.Context, force bool) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		query := `SELECT a.id FROM asset a`
		if !force {
			query += ` JOIN asset_job_status js ON js."assetId"=a.id`
		}
		query += ` WHERE a."deletedAt" IS NULL AND a.visibility<>'hidden'`
		if !force {
			query += ` AND js."ocrAt" IS NULL`
		}
		rows, err := s.pool.Query(ctx, query)
		if err != nil {
			yield("", workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				yield("", workerStoreFailure(err))
				return
			}
			if !yield(id, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield("", workerStoreFailure(err))
		}
	}
}

// WorkerOCRAsset 在 ctx 下读取 id 的原 scalar preview 查询；无资产为 nil，重复 preview 的 SQL 错误保留。
func (s *IdentityStore) WorkerOCRAsset(ctx context.Context, id string) (*ports.WorkerOCRAsset, error) {
	raw, err := s.queries.WorkerOCRAsset(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var asset ports.WorkerOCRAsset
	if err := json.Unmarshal(raw, &asset); err != nil {
		return nil, err
	}
	return &asset, nil
}

// DeleteWorkerOCR 在 ctx 下把原两个 TRUNCATE 放入同一事务；失败通过独立清理 context 回滚，不触及媒体。
func (s *IdentityStore) DeleteWorkerOCR(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	q := sqlcgen.New(tx)
	if err := q.DeleteWorkerOCRRows(ctx); err != nil {
		return workerStoreFailure(err)
	}
	if err := q.DeleteWorkerOCRSearch(ctx); err != nil {
		return workerStoreFailure(err)
	}
	return workerStoreFailure(tx.Commit(ctx))
}

// SaveWorkerOCR 在 ctx 下以单条 CTE 原子替换 id 的 rows/search；空 rows 清空原 OCR 与搜索，其他资产保留。
func (s *IdentityStore) SaveWorkerOCR(ctx context.Context, id string, rows []ports.WorkerOCRRow, search string) error {
	if rows == nil {
		rows = []ports.WorkerOCRRow{}
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return workerStoreFailure(s.queries.SaveWorkerOCR(ctx, sqlcgen.SaveWorkerOCRParams{AssetID: id, Rows: raw, SearchText: search}))
}

// MarkWorkerOCR 对 id 单独提交 now，保留所有其他处理阶段的时间列。
func (s *IdentityStore) MarkWorkerOCR(ctx context.Context, id string, now time.Time) error {
	return workerStoreFailure(s.queries.MarkWorkerOCR(ctx, sqlcgen.MarkWorkerOCRParams{AssetID: id, Now: now}))
}

// QueueWorkerOCRTasks 在 ctx 下提交 ids 的普通排队代次与 now，不重置既有 attempts。
func (s *IdentityStore) QueueWorkerOCRTasks(ctx context.Context, ids []string, now time.Time) error {
	return workerStoreFailure(s.queries.QueueWorkerOCRTasks(ctx, sqlcgen.QueueWorkerOCRTasksParams{Ids: ids, Now: now}))
}

// FailWorkerOCRTask 在 ctx 下尽力将单资产 ocr 阶段标记 cause；调用方决定是否忽略二次失败。
func (s *IdentityStore) FailWorkerOCRTask(ctx context.Context, id string, cause error) error {
	return s.FailWorkerTask(ctx, domain.WorkerTaskRef{AssetID: id, Stage: "ocr"}, cause, false)
}
