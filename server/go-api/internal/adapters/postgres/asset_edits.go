package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// AssetEditState 在 ctx 下读取 id 的原图片属性；只使用原 EXIF 尺寸，不以当前编辑尺寸替代。
func (s *MediaStore) AssetEditState(ctx context.Context, id string) (domain.AssetEditState, error) {
	r, e := s.q.AssetEditState(ctx, id)
	state := domain.AssetEditState{Type: string(r.Type), OriginalPath: r.OriginalPath, OriginalFileName: r.OriginalFileName, MotionID: r.LivePhotoVideoId, Orientation: r.Orientation, ProjectionType: r.ProjectionType}
	if r.ExifImageWidth != nil {
		state.Width = int64(*r.ExifImageWidth)
	}
	if r.ExifImageHeight != nil {
		state.Height = int64(*r.ExifImageHeight)
	}
	return state, databaseError(e)
}

// AssetEdits 在 ctx 下按 sequence 读取 id 的真实编辑收据，空集返回非 nil 切片。
func (s *MediaStore) AssetEdits(ctx context.Context, id string) ([]domain.AssetEdit, error) {
	rows, e := s.q.ReadAssetEdits(ctx, id)
	out := make([]domain.AssetEdit, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.AssetEdit{ID: r.ID, Action: r.Action, Parameters: r.Parameters})
	}
	return out, e
}

// ReplaceAssetEdits 在 ctx 的事务中原子替换 id/edits；每条按原序号插入，任何错误回滚整个编辑列表。
func (s *MediaStore) ReplaceAssetEdits(ctx context.Context, id string, edits []domain.AssetEdit) ([]domain.AssetEdit, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if e = q.ClearAssetEdits(ctx, id); e != nil {
		return nil, e
	}
	out := make([]domain.AssetEdit, 0, len(edits))
	for i, edit := range edits {
		r, e := q.InsertAssetEdit(ctx, sqlcgen.InsertAssetEditParams{AssetId: id, Action: edit.Action, Parameters: edit.Parameters, Sequence: int32(i)})
		if e != nil {
			return nil, e
		}
		out = append(out, domain.AssetEdit{ID: r.ID, Action: r.Action, Parameters: r.Parameters})
	}
	if e = tx.Commit(ctx); e != nil {
		return nil, e
	}
	return out, nil
}
