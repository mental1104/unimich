package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerFollowUpAsset 在ctx下读取原不带关系的资产；缺失为nil，不加删除/离线过滤。
func (s *IdentityStore) WorkerFollowUpAsset(ctx context.Context, id string) (*ports.WorkerFollowUpAsset, error) {
	row, err := s.queries.WorkerFollowUpAsset(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	asset := assetReadModel(row.Asset)
	if !row.Asset.IsOffline && row.Asset.ClientChecksum != nil {
		asset.Hash = row.Asset.ClientChecksum
	}
	return &ports.WorkerFollowUpAsset{Asset: asset, StackID: row.Asset.StackId}, nil
}

// WorkerFollowUpUpload 在ctx下读取原完整上传通知快照；空bytea客户端指纹仍按JS truthy选用。
func (s *IdentityStore) WorkerFollowUpUpload(ctx context.Context, id string) (*ports.WorkerFollowUpUpload, error) {
	row, err := s.queries.WorkerFollowUpUpload(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	asset := assetReadModel(row.Asset)
	if !row.Asset.IsOffline && row.Asset.ClientChecksum != nil {
		asset.Hash = row.Asset.ClientChecksum
	}
	return &ports.WorkerFollowUpUpload{View: ports.WorkerMetadataNotificationAsset{Asset: asset, EXIF: row.Exif, Tags: row.Tags, People: row.People}, StackID: row.Asset.StackId}, nil
}

// WorkerFollowUpEdits 在ctx下读取原sync编辑字段，JSON parameters不二次归一，空列表保留[]。
func (s *IdentityStore) WorkerFollowUpEdits(ctx context.Context, id string) (json.RawMessage, error) {
	rows, err := s.queries.WorkerFollowUpEdits(ctx, id)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	values := make([]struct {
		ID         string          `json:"id"`
		AssetID    string          `json:"assetId"`
		Sequence   int32           `json:"sequence"`
		Action     string          `json:"action"`
		Parameters json.RawMessage `json:"parameters"`
	}, 0, len(rows))
	for _, row := range rows {
		values = append(values, struct {
			ID         string          `json:"id"`
			AssetID    string          `json:"assetId"`
			Sequence   int32           `json:"sequence"`
			Action     string          `json:"action"`
			Parameters json.RawMessage `json:"parameters"`
		}{row.ID, row.AssetId, row.Sequence, row.Action, row.Parameters})
	}
	return json.Marshal(values)
}

// QueueWorkerFollowUpTasks 在ctx下按原阶段批次提交queued，不重置attempts；空列表无需查询。
func (s *IdentityStore) QueueWorkerFollowUpTasks(ctx context.Context, stage string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return workerStoreFailure(s.queries.QueueRequestedAssetTasks(ctx, sqlcgen.QueueRequestedAssetTasksParams{Ids: ids, Task: stage, ResetAttempts: false}))
}

// FailWorkerFollowUpTasks 在Redis失败后尽力记录本批阶段失败，按原UTF16错误上限裁剪；各阶段独立提交。
func (s *IdentityStore) FailWorkerFollowUpTasks(ctx context.Context, stage string, ids []string, cause error) error {
	if len(ids) == 0 {
		return nil
	}
	return workerStoreFailure(s.queries.FailRequestedAssetTasks(ctx, sqlcgen.FailRequestedAssetTasksParams{Ids: ids, Task: stage, Message: workerTaskErrorText(cause)}))
}

var _ ports.WorkerFollowUpStore = (*IdentityStore)(nil)
