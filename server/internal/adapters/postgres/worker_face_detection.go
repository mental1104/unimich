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
	"log/slog"
	"sync"
	"time"
)

// WorkerFaceDetectionAssets 保留原 fileCreatedAt DESC 排序；onlyUnrecognized 仅表示 JSON force 显式 false。
func (s *IdentityStore) WorkerFaceDetectionAssets(ctx context.Context, onlyUnrecognized bool) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		query := `SELECT a.id FROM asset a JOIN asset_job_status js ON js."assetId"=a.id WHERE a.visibility<>'hidden' AND a."deletedAt" IS NULL AND EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview')`
		if onlyUnrecognized {
			query += ` AND js."facesRecognizedAt" IS NULL`
		}
		query += ` ORDER BY a."fileCreatedAt" DESC`
		rows, err := s.pool.Query(ctx, query)
		if err != nil {
			yield("", workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				yield("", workerStoreFailure(err))
				return
			}
			if !yield(id, nil) {
				return
			}
		}
		if err = rows.Err(); err != nil {
			yield("", workerStoreFailure(err))
		}
	}
}

// WorkerFaceDetectionAsset 在 ctx 下读取原快照；缺少资产或 EXIF 都返回 nil，不越过原内连接。
func (s *IdentityStore) WorkerFaceDetectionAsset(ctx context.Context, id string) (*ports.WorkerFaceDetectionAsset, error) {
	raw, err := s.queries.WorkerFaceDetectionAsset(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var asset ports.WorkerFaceDetectionAsset
	if err = json.Unmarshal(raw, &asset); err != nil {
		return nil, err
	}
	return &asset, nil
}

// DeleteWorkerMachineLearningFaces 只删除原 machine-learning 来源，实际外键级联由数据库维护。
func (s *IdentityStore) DeleteWorkerMachineLearningFaces(ctx context.Context) error {
	return workerStoreFailure(s.queries.DeleteWorkerMachineLearningFaces(ctx))
}

// VacuumWorkerFaceDetection 并行处理原三表：VACUUM 错误按原行为只警告，然后仍执行 REINDEX CONCURRENTLY。
// 等待所有本轮操作退出后返回首个 reindex 错误，避免角色关闭时遗留数据库工作。
func (s *IdentityStore) VacuumWorkerFaceDetection(ctx context.Context) error {
	var work sync.WaitGroup
	failures := make(chan error, 3)
	for _, table := range []string{"asset_face", "person", "face_search"} {
		work.Add(1)
		go func() {
			defer work.Done()
			if _, err := s.pool.Exec(ctx, "VACUUM ANALYZE "+table); err != nil {
				slog.Warn("Failed to vacuum table", "table", table, "error", err)
			}
			if _, err := s.pool.Exec(ctx, "REINDEX TABLE CONCURRENTLY "+table); err != nil {
				failures <- workerStoreFailure(err)
			}
		}()
	}
	work.Wait()
	close(failures)
	for err := range failures {
		return err
	}
	return nil
}

// RefreshWorkerDetectedFaces 在 ctx 下以原单语句 CTE 原子新增/移除/插入向量，空 slice 也编码为数组。
func (s *IdentityStore) RefreshWorkerDetectedFaces(ctx context.Context, added []ports.WorkerDetectionFaceInsert, removed []string, embeddings []ports.WorkerDetectionEmbedding) error {
	if added == nil {
		added = []ports.WorkerDetectionFaceInsert{}
	}
	if embeddings == nil {
		embeddings = []ports.WorkerDetectionEmbedding{}
	}
	a, err := json.Marshal(added)
	if err != nil {
		return err
	}
	e, err := json.Marshal(embeddings)
	if err != nil {
		return err
	}
	return workerStoreFailure(s.queries.RefreshWorkerDetectedFaces(ctx, sqlcgen.RefreshWorkerDetectedFacesParams{Added: a, Removed: removed, Embeddings: e}))
}

// MarkWorkerFacesDetected 独立提交当前资产原 facesRecognizedAt，不覆盖其他阶段时间。
func (s *IdentityStore) MarkWorkerFacesDetected(ctx context.Context, id string, now time.Time) error {
	return workerStoreFailure(s.queries.MarkWorkerFacesDetected(ctx, sqlcgen.MarkWorkerFacesDetectedParams{AssetID: id, Now: now}))
}

// QueueWorkerFaceDetectionTasks 在 ctx 下先提交原普通阶段账本，保留尝试次数。
func (s *IdentityStore) QueueWorkerFaceDetectionTasks(ctx context.Context, ids []string, now time.Time) error {
	return workerStoreFailure(s.queries.QueueWorkerFaceDetectionTasks(ctx, sqlcgen.QueueWorkerFaceDetectionTasksParams{Ids: ids, Now: now}))
}

// FailWorkerFaceDetectionTask 尽力更新单项失败资料，调用方决定是否忽略二次错误。
func (s *IdentityStore) FailWorkerFaceDetectionTask(ctx context.Context, id string, cause error) error {
	return s.FailWorkerTask(ctx, domain.WorkerTaskRef{AssetID: id, Stage: "face-detection"}, cause, false)
}
