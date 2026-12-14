package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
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
	if patch.Latitude != nil {
		result = append(result, "latitude")
	}
	if patch.Longitude != nil {
		result = append(result, "longitude")
	}
	if patch.RatingSet {
		result = append(result, "rating")
	}
	return result
}

// PatchEXIF 一次编辑使用同一事务。时间编辑先补齐缺失的 EXIF 行，随后再应用同批的其他字段。
func (s *MediaStore) PatchEXIF(ctx context.Context, userID string, ids []string, patch domain.EXIFPatch, single bool) error {
	if len(ids) == 0 {
		return nil
	}
	if single {
		ids = ids[:1]
	}
	properties := editProperties(patch)
	capture := patch.Date != nil || patch.RelativeMinutes != 0 || patch.Zone != nil
	geo := patch.Latitude != nil || patch.Longitude != nil
	if !capture && !geo {
		return patchEXIF(ctx, s.q, userID, ids, patch, properties, single)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if capture {
			if err := saveCaptureEdit(ctx, q, userID, ids, patch); err != nil {
				return err
			}
		}
		if err := patchEXIF(ctx, q, userID, ids, patch, properties, single); err != nil || !geo {
			return err
		}
		_, err := tx.Exec(ctx, supersedeGeoFillSQL, userID, ids)
		return err
	})
}

// 缺少时区标签时按已有的拍摄瞬间与当地时间还原偏移，避免采用浏览器或数据库的时区。
func captureEditZone(row sqlcgen.AssetCaptureEditsRow, explicit *string) string {
	if explicit != nil {
		return *explicit
	}
	if row.TimeZone != nil && *row.TimeZone != "" {
		return *row.TimeZone
	}
	offset := row.LocalDateTime.Sub(row.FileCreatedAt)
	if offset == 0 || offset%time.Minute != 0 || offset < -14*time.Hour || offset > 14*time.Hour {
		return "UTC"
	}
	return row.Instant.In(time.FixedZone("", int(offset/time.Second))).Format("-07:00")
}

func saveCaptureEdit(ctx context.Context, q *sqlcgen.Queries, userID string, ids []string, patch domain.EXIFPatch) error {
	locked, err := q.LockAssetCapture(ctx, sqlcgen.LockAssetCaptureParams{UserID: userID, Ids: ids})
	if err != nil {
		return err
	}
	unique := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		unique[id] = struct{}{}
	}
	if len(locked) != len(unique) {
		return &domain.Fault{Kind: domain.Invalid, Message: "Not found or no asset.update access"}
	}
	rows, err := q.AssetCaptureEdits(ctx, sqlcgen.AssetCaptureEditsParams{UserID: userID, Ids: locked, OriginalDate: patch.Date, Delta: patch.RelativeMinutes})
	if err != nil {
		return err
	}
	input := sqlcgen.SaveAssetCaptureParams{UserID: userID}
	zones := map[string]*time.Location{}
	for _, row := range rows {
		zone := captureEditZone(row, patch.Zone)
		loc := zones[zone]
		if loc == nil {
			loc = domain.CaptureTimeLocation(zone)
			if loc == nil {
				return &domain.Fault{Kind: domain.Invalid, Message: "Invalid capture time zone"}
			}
			zones[zone] = loc
		}
		input.Ids = append(input.Ids, row.ID)
		input.Instants = append(input.Instants, row.Instant)
		input.Zones = append(input.Zones, zone)
		input.Walls = append(input.Walls, domain.CaptureWallTime(row.Instant.In(loc)))
	}
	n, err := q.SaveAssetCapture(ctx, input)
	if err != nil {
		return err
	}
	if n != int64(len(locked)) {
		return errors.New("incomplete asset capture update")
	}
	return nil
}

func patchEXIF(ctx context.Context, q *sqlcgen.Queries, userID string, ids []string, patch domain.EXIFPatch, properties []string, single bool) error {
	if len(properties) == 0 {
		return nil
	}
	if single {
		return q.UpsertAssetEditEXIF(ctx, sqlcgen.UpsertAssetEditEXIFParams{ID: ids[0], UserID: userID, Description: patch.Description, Latitude: patch.Latitude, Longitude: patch.Longitude, Rating: patch.Rating, Properties: properties, SetRating: patch.RatingSet})
	}
	return q.PatchAssetEditEXIF(ctx, sqlcgen.PatchAssetEditEXIFParams{Ids: ids, UserID: userID, Description: patch.Description, Latitude: patch.Latitude, Longitude: patch.Longitude, Rating: patch.Rating, Properties: properties, SetRating: patch.RatingSet})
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
