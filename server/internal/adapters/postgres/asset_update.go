package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// MutationState 在 ctx 下读取 id 的最小状态，不将缺失记录当成空的可修改资产。
func (s *MediaStore) MutationState(ctx context.Context, id string) (domain.AssetMutationState, error) {
	row, e := s.q.AssetMutationState(ctx, id)
	return domain.AssetMutationState{ID: row.ID, OwnerID: row.OwnerId, Type: row.Type, Visibility: string(row.Visibility), OriginalPath: row.OriginalPath, MotionID: row.LivePhotoVideoId}, databaseError(e)
}

// PatchAssetFields 在 ctx 下只更新 userID 的 ids；patch 没有字段时不触发原 updatedAt/updateId。
func (s *MediaStore) PatchAssetFields(ctx context.Context, userID string, ids []string, patch domain.AssetFieldsPatch) (int64, error) {
	if len(ids) == 0 || patch.Favorite == nil && patch.Visibility == nil && !patch.SetMotion && !patch.SetDuplicate {
		return 0, nil
	}
	var visibility *sqlcgen.AssetVisibilityEnum
	if patch.Visibility != nil {
		value := sqlcgen.AssetVisibilityEnum(*patch.Visibility)
		visibility = &value
	}
	return s.q.PatchAssetFields(ctx, sqlcgen.PatchAssetFieldsParams{Favorite: patch.Favorite, Visibility: visibility, SetMotion: patch.SetMotion, MotionID: patch.MotionID, SetDuplicate: patch.SetDuplicate, DuplicateID: patch.DuplicateID, UserID: userID, Ids: ids})
}

// editProperties 从 patch 的显式值构造原可锁字段列表，null 评级仍是一次有效编辑。
func editProperties(patch domain.EXIFPatch) []string {
	result := []string{}
	if patch.Description != nil {
		result = append(result, "description")
	}
	if patch.Date != nil {
		result = append(result, "dateTimeOriginal")
	}
	if patch.Latitude != nil {
		result = append(result, "latitude")
	}
	if patch.Longitude != nil {
		result = append(result, "longitude")
	}
	if patch.RatingSet {
		result = append(result, "rating")
	}
	if patch.Zone != nil {
		result = append(result, "timeZone")
	}
	return result
}

// PatchEXIF 在 ctx 下按原 single/bulk 差异写入 userID 的 ids，日期保留 PostgreSQL 原解析及失败行为。
func (s *MediaStore) PatchEXIF(ctx context.Context, userID string, ids []string, patch domain.EXIFPatch, single bool) error {
	if len(ids) == 0 {
		return nil
	}
	properties := editProperties(patch)
	if len(properties) == 0 {
		return nil
	}
	if patch.Latitude == nil && patch.Longitude == nil {
		return patchEXIF(ctx, s.q, userID, ids, patch, properties, single)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := patchEXIF(ctx, s.q.WithTx(tx), userID, ids, patch, properties, single); err != nil {
			return err
		}
		if single {
			ids = ids[:1]
		}
		_, err := tx.Exec(ctx, supersedeGeoFillSQL, userID, ids)
		return err
	})
}

func patchEXIF(ctx context.Context, q *sqlcgen.Queries, userID string, ids []string, patch domain.EXIFPatch, properties []string, single bool) error {
	if single {
		return q.UpsertAssetEditEXIF(ctx, sqlcgen.UpsertAssetEditEXIFParams{ID: ids[0], UserID: userID, Description: patch.Description, OriginalDate: patch.Date, Zone: patch.Zone, Latitude: patch.Latitude, Longitude: patch.Longitude, Rating: patch.Rating, Properties: properties, SetDate: patch.Date != nil, SetRating: patch.RatingSet})
	}
	return q.PatchAssetEditEXIF(ctx, sqlcgen.PatchAssetEditEXIFParams{Ids: ids, UserID: userID, Description: patch.Description, OriginalDate: patch.Date, Zone: patch.Zone, Latitude: patch.Latitude, Longitude: patch.Longitude, Rating: patch.Rating, Properties: properties, SetDate: patch.Date != nil, SetRating: patch.RatingSet})
}

// ShiftEXIF 在 ctx 下为 userID 的 ids 调整 delta 分钟，可选 zone 保留原 IANA/固定时区文本，不更改原片。
func (s *MediaStore) ShiftEXIF(ctx context.Context, userID string, ids []string, delta int64, zone *string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.q.ShiftAssetEditEXIF(ctx, sqlcgen.ShiftAssetEditEXIFParams{Ids: ids, UserID: userID, Delta: delta, Zone: zone})
}

// RemoveAssetAlbums 在 ctx 下移除 userID 的 ids 的全部相簿关系，不把相簿成员当作资产修改者。
func (s *MediaStore) RemoveAssetAlbums(ctx context.Context, userID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.q.RemoveMutableAssetAlbums(ctx, sqlcgen.RemoveMutableAssetAlbumsParams{Ids: ids, UserID: userID})
}

var _ ports.AssetUpdateStore = (*MediaStore)(nil)

// UpdatedAssetRecord 为 ctx 下已通过写权限的 id 返回原 update returning 的裸资产形状；不重新施加读取权限。
func (s *MediaStore) UpdatedAssetRecord(ctx context.Context, id string, withEXIF bool) (domain.AssetDetail, error) {
	row, e := s.q.AssetDetail(ctx, id)
	if e != nil {
		return domain.AssetDetail{}, databaseError(e)
	}
	result := assetReadModel(row)
	if withEXIF {
		exif, e := s.q.AssetEXIF(ctx, id)
		if e != nil && !errors.Is(e, pgx.ErrNoRows) {
			return result, e
		}
		if e == nil {
			result.EXIF = assetEXIFModel(exif)
		}
	}
	return result, nil
}
