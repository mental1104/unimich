package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerThumbnailAsset 在ctx下固定原完整快照，原inner EXIF缺行与无资产同为nil，不额外隐藏已删除资产。
func (s *IdentityStore) WorkerThumbnailAsset(ctx context.Context, id string) (*ports.WorkerThumbnailAssetData, error) {
	raw, err := s.queries.WorkerThumbnailAssetSnapshot(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var asset ports.WorkerThumbnailAssetData
	if err = json.Unmarshal(raw, &asset); err != nil {
		return nil, err
	}
	return &asset, nil
}

// WorkerThumbnailOriginal 复用原AssetOriginal逻辑版本快照选择，不读取NAS可能后来替换的主体。
func (s *IdentityStore) WorkerThumbnailOriginal(ctx context.Context, id string) (string, []byte, error) {
	row, err := s.queries.AssetOriginal(ctx, sqlcgen.AssetOriginalParams{ID: id, Edited: false})
	if err != nil {
		return "", nil, workerStoreFailure(err)
	}
	return row.OriginalPath, row.BackupMetadata, nil
}

// WorkerThumbnailFaces 保留原X1排序和real字段文本精度，不加载未使用的分享对象。
func (s *IdentityStore) WorkerThumbnailFaces(ctx context.Context, id string) ([]ports.WorkerThumbnailFace, error) {
	rows, err := s.queries.WorkerThumbnailFaceVisibility(ctx, id)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	faces := make([]ports.WorkerThumbnailFace, 0, len(rows))
	for _, raw := range rows {
		var face ports.WorkerThumbnailFace
		if err = json.Unmarshal(raw, &face); err != nil {
			return nil, err
		}
		faces = append(faces, face)
	}
	return faces, nil
}

// WorkerThumbnailOCR 不增加isVisible筛选或排序，供原裁剪可见性和搜索词计算使用。
func (s *IdentityStore) WorkerThumbnailOCR(ctx context.Context, id string) ([]ports.WorkerThumbnailOCR, error) {
	rows, err := s.queries.WorkerThumbnailOCRVisibility(ctx, id)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	result := make([]ports.WorkerThumbnailOCR, 0, len(rows))
	for _, raw := range rows {
		var box ports.WorkerThumbnailOCR
		if err = json.Unmarshal(raw, &box); err != nil {
			return nil, err
		}
		result = append(result, box)
	}
	return result, nil
}

// SetWorkerThumbnailFaces 用原两条UPDATE及一个事务；空列表不启动事务，不合并不同visibility语句触发器。
func (s *IdentityStore) SetWorkerThumbnailFaces(ctx context.Context, visible, hidden []string) error {
	if len(visible) == 0 && len(hidden) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return workerStoreFailure(err)
	}
	defer tx.Rollback(context.Background())
	if len(visible) > 0 {
		if _, err = tx.Exec(ctx, `UPDATE asset_face SET "isVisible"=true WHERE id=ANY($1::uuid[])`, visible); err != nil {
			return workerStoreFailure(err)
		}
	}
	if len(hidden) > 0 {
		if _, err = tx.Exec(ctx, `UPDATE asset_face SET "isVisible"=false WHERE id=ANY($1::uuid[])`, hidden); err != nil {
			return workerStoreFailure(err)
		}
	}
	return workerStoreFailure(tx.Commit(ctx))
}

// SetWorkerThumbnailOCR 即使无框更新仍在同一事务UPDATE已有搜索行，不INSERT缺失搜索行。
func (s *IdentityStore) SetWorkerThumbnailOCR(ctx context.Context, id string, visible, hidden []string, text string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return workerStoreFailure(err)
	}
	defer tx.Rollback(context.Background())
	if len(visible) > 0 {
		if _, err = tx.Exec(ctx, `UPDATE asset_ocr SET "isVisible"=true WHERE id=ANY($1::uuid[])`, visible); err != nil {
			return workerStoreFailure(err)
		}
	}
	if len(hidden) > 0 {
		if _, err = tx.Exec(ctx, `UPDATE asset_ocr SET "isVisible"=false WHERE id=ANY($1::uuid[])`, hidden); err != nil {
			return workerStoreFailure(err)
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE ocr_search SET text=$2 WHERE "assetId"=$1`, id, text); err != nil {
		return workerStoreFailure(err)
	}
	return workerStoreFailure(tx.Commit(ctx))
}

// UpsertWorkerThumbnailFiles 一条SQL提交全部需要更新的文件，不提交未变化记录。
func (s *IdentityStore) UpsertWorkerThumbnailFiles(ctx context.Context, files []ports.WorkerThumbnailFile) error {
	raw, err := json.Marshal(files)
	if err != nil {
		return err
	}
	return workerStoreFailure(s.queries.UpsertWorkerThumbnailFiles(ctx, raw))
}

// DeleteWorkerThumbnailFiles 只删除登记行，物理旧文件随后由已有后台队列清理。
func (s *IdentityStore) DeleteWorkerThumbnailFiles(ctx context.Context, ids []string) error {
	return workerStoreFailure(s.queries.DeleteWorkerThumbnailFiles(ctx, ids))
}

// SaveWorkerThumbnailHash 独立更新hash，不与文件或尺寸合并成新事务。
func (s *IdentityStore) SaveWorkerThumbnailHash(ctx context.Context, id string, hash []byte) error {
	return workerStoreFailure(s.queries.SaveWorkerThumbnailHash(ctx, sqlcgen.SaveWorkerThumbnailHashParams{ID: id, Hash: hash}))
}

// SaveWorkerThumbnailDimensions 保留原编辑后整数尺寸，独立执行asset UPDATE触发器。
func (s *IdentityStore) SaveWorkerThumbnailDimensions(ctx context.Context, id string, width, height float64) error {
	return workerStoreFailure(s.queries.SaveWorkerThumbnailDimensions(ctx, sqlcgen.SaveWorkerThumbnailDimensionsParams{ID: id, Width: int32(width), Height: int32(height)}))
}

var _ ports.WorkerThumbnailAssetStore = (*IdentityStore)(nil)
