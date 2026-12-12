package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerMetadataStackableImage 在ctx下判断照片是否在配对统计范围内；SQL错误传播。
func (s *IdentityStore) WorkerMetadataStackableImage(ctx context.Context, id string) (bool, error) {
	value, err := s.queries.WorkerMetadataStackableImage(ctx, id)
	return value, workerStoreFailure(err)
}

// WorkerMetadataReferenceCandidate 在ctx下按id及显式library/两根前缀查询；不满足原准入返回nil，不读取媒体。
func (s *IdentityStore) WorkerMetadataReferenceCandidate(ctx context.Context, id, library, historicalPrefix, uploadPrefix string) (*ports.WorkerMetadataReferenceCandidate, error) {
	row, err := s.queries.WorkerMetadataReferenceCandidate(ctx, sqlcgen.WorkerMetadataReferenceCandidateParams{AssetID: id, LibraryID: library, HistoricalPrefix: historicalPrefix, UploadPrefix: uploadPrefix})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	return &ports.WorkerMetadataReferenceCandidate{ID: row.ID, UpdateID: row.UpdateId, HasEmbedding: row.HasEmbedding}, nil
}

// QueueWorkerMetadataEventTask 在ctx下为id记录原stage的queued代次；仅供固定RAW/thumbnail事件调用，不重置attempts。
func (s *IdentityStore) QueueWorkerMetadataEventTask(ctx context.Context, id, stage string) error {
	return workerStoreFailure(s.queries.QueueRequestedAssetTasks(ctx, sqlcgen.QueueRequestedAssetTasksParams{Ids: []string{id}, Task: stage, ResetAttempts: false}))
}

// FailWorkerMetadataEventTask 在ctx下保存id/stage派发失败，cause按原UTF16上限裁剪；不替换先前queued记录。
func (s *IdentityStore) FailWorkerMetadataEventTask(ctx context.Context, id, stage string, cause error) error {
	return workerStoreFailure(s.queries.FailRequestedAssetTasks(ctx, sqlcgen.FailRequestedAssetTasksParams{Ids: []string{id}, Task: stage, Message: workerTaskErrorText(cause)}))
}

var _ ports.WorkerMetadataEventStore = (*IdentityStore)(nil)

// WorkerMetadataNotificationAsset 在ctx下以单条原语义快照加载id及viewer人物版本；缺资产返回nil，不读owner/stack/任务。
func (s *IdentityStore) WorkerMetadataNotificationAsset(ctx context.Context, id, viewer string) (*ports.WorkerMetadataNotificationAsset, error) {
	row, err := s.queries.WorkerMetadataNotificationAsset(ctx, sqlcgen.WorkerMetadataNotificationAssetParams{AssetID: id, ViewerID: viewer})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	asset := assetReadModel(row.Asset)
	// 原JS空Buffer仍为truthy；此通知分支不能用len>0把已保存空客户端指纹退回原checksum。
	if !row.Asset.IsOffline && row.Asset.ClientChecksum != nil {
		asset.Hash = row.Asset.ClientChecksum
	}
	return &ports.WorkerMetadataNotificationAsset{Asset: asset, EXIF: row.Exif, Tags: row.Tags, People: row.People}, nil
}

// WorkflowTriggerIDs 为worker在ctx下复用原候选SQL，包含disabled项；服务端错误保持原Node message用于任务账本。
func (s *IdentityStore) WorkflowTriggerIDs(ctx context.Context, owner, trigger string) ([]string, error) {
	ids, err := s.queries.WorkflowTriggerIDs(ctx, sqlcgen.WorkflowTriggerIDsParams{OwnerId: owner, Trigger: trigger})
	return ids, workerStoreFailure(err)
}

// MarkEmptyMedia 复用缩略图已有跳过原因，不制造一次缩略图尝试。重新提取到有效流后由正常入队路径清除。
func (s *IdentityStore) MarkEmptyMedia(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO fork_asset_task_status ("assetId","taskName",status,"completedAt","errorMessage")
 VALUES ($1,'thumbnail-generation','skipped',now(),'no-media-streams')
 ON CONFLICT ("assetId","taskName") DO UPDATE SET status='skipped',generation=fork_asset_task_status.generation+1,
 "queuedAt"=NULL,"startedAt"=NULL,"completedAt"=now(),"failedAt"=NULL,"updatedAt"=now(),"errorMessage"=excluded."errorMessage"`, id)
	return workerStoreFailure(err)
}
