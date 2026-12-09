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

// WorkerVideoAssets 保留原VIDEO/未删除流，不排除hidden；非force只看任意edited状态的encoded_video是否存在。
func (s *IdentityStore) WorkerVideoAssets(ctx context.Context, force bool) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		query := `SELECT a.id FROM asset a WHERE a.type='VIDEO' AND a."deletedAt"IS NULL`
		if !force {
			query += ` AND NOT EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='encoded_video')`
		}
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

// WorkerVideoAsset 固定原单视频快照，inner元数据缺失与无资产同为nil，不在此执行ffprobe或修补数据。
func (s *IdentityStore) WorkerVideoAsset(ctx context.Context, id string) (*ports.WorkerVideoAsset, error) {
	raw, err := s.queries.WorkerVideoAssetSnapshot(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var asset ports.WorkerVideoAsset
	if err = json.Unmarshal(raw, &asset); err != nil {
		return nil, err
	}
	return &asset, nil
}

// QueueWorkerVideoTasks 在ctx下只对已启用的生产批次提交video-encoding排队状态，保留旧attempts。
func (s *IdentityStore) QueueWorkerVideoTasks(ctx context.Context, ids []string, now time.Time) error {
	return workerStoreFailure(s.queries.QueueWorkerVideoTasks(ctx, sqlcgen.QueueWorkerVideoTasksParams{Ids: ids, Now: now}))
}

// FailWorkerVideoTask 保留入队失败后尽力标记原阶段的行为，由应用决定是否忽略二次错误。
func (s *IdentityStore) FailWorkerVideoTask(ctx context.Context, id string, cause error) error {
	return s.FailWorkerTask(ctx, domain.WorkerTaskRef{AssetID: id, Stage: "video-encoding"}, cause, false)
}

// UpsertWorkerVideoFile 独立提交编码文件路径，保留默认未编辑以及其他文件元数据。
func (s *IdentityStore) UpsertWorkerVideoFile(ctx context.Context, id, path string) error {
	return workerStoreFailure(s.queries.UpsertWorkerVideoFile(ctx, sqlcgen.UpsertWorkerVideoFileParams{AssetID: id, Path: path}))
}

// DeleteWorkerVideoFile 仅删除给定旧记录；FileDelete已由应用在此之前独立派发。
func (s *IdentityStore) DeleteWorkerVideoFile(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.DeleteWorkerVideoFile(ctx, id))
}

var _ ports.WorkerVideoStore = (*IdentityStore)(nil)
