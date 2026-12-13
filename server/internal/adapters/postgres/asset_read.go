package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// CanReadMedia 在 ctx 下核对 userID 对 id 的真实资源权限，elevated 不扩展到他人锁定资产。
func (s *MediaStore) CanReadMedia(ctx context.Context, userID, id string, elevated bool) (bool, error) {
	// 常见的本人读取仅查主键；未命中时保留相簿、实况视频及伙伴共享判定。
	owner, e := s.q.MediaReadableOwner(ctx, sqlcgen.MediaReadableOwnerParams{ID: id, OwnerId: userID, Elevated: elevated})
	if e != nil || owner {
		return owner, e
	}
	ids, e := s.q.ShareableAlbumAssets(ctx, sqlcgen.ShareableAlbumAssetsParams{UserID: userID, Ids: []string{id}})
	return len(ids) > 0, e
}

// assetReadModel 将 row 的持久化值映射到独立领域值；客户端指纹沿用 offline 分支选择。
func assetReadModel(row sqlcgen.Asset) domain.AssetDetail {
	hash := row.Checksum
	if !row.IsOffline && len(row.ClientChecksum) > 0 {
		hash = row.ClientChecksum
	}
	return domain.AssetDetail{ID: row.ID, OwnerID: row.OwnerId, Type: row.Type, OriginalPath: row.OriginalPath, OriginalName: row.OriginalFileName, Visibility: string(row.Visibility), CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, FileCreatedAt: row.FileCreatedAt, FileModifiedAt: row.FileModifiedAt, LocalDateTime: row.LocalDateTime, LibraryID: row.LibraryId, LivePhotoVideoID: row.LivePhotoVideoId, DuplicateID: row.DuplicateId, DeletedAt: row.DeletedAt, Duration: row.Duration, Width: row.Width, Height: row.Height, Hash: hash, Thumbhash: row.Thumbhash, Favorite: row.IsFavorite, Offline: row.IsOffline, Edited: row.IsEdited}
}

// assetEXIFModel 映射 row 的公开 EXIF 字段，不向应用暴露完整数据库类型。
func assetEXIFModel(row sqlcgen.AssetEXIFRow) *domain.AssetEXIF {
	// 原实体关联通过 PostgreSQL JSON 返回时间文本；保留其偏移与小数，空串只表示 SQL NULL。
	var original, modified *string
	if row.OriginalDatetimeText != "" {
		original = &row.OriginalDatetimeText
	}
	if row.ModifiedDatetimeText != "" {
		modified = &row.ModifiedDatetimeText
	}
	return &domain.AssetEXIF{Make: row.Make, Model: row.Model, Orientation: row.Orientation, LensModel: row.LensModel, ExposureTime: row.ExposureTime, TimeZone: row.TimeZone, City: row.City, State: row.State, Country: row.Country, ProjectionType: row.ProjectionType, Width: row.ExifImageWidth, Height: row.ExifImageHeight, ISO: row.Iso, Rating: row.Rating, Size: row.FileSizeInByte, FNumber: row.FNumber, FocalLength: row.FocalLength, Latitude: row.Latitude, Longitude: row.Longitude, OriginalAt: original, ModifiedAt: modified, Description: row.Description}
}

// AssetDetail 在 ctx 下为 id 加载真实关联，viewerID 决定人物命名版本，tasks 限定账本是否加载。
func (s *MediaStore) AssetDetail(ctx context.Context, id, viewerID string, tasks bool) (domain.AssetDetail, error) {
	detail, e := s.q.PhotoDetailWithBalance(ctx, id)
	row := detail.Asset
	if e != nil {
		return domain.AssetDetail{}, databaseError(e)
	}
	result := assetReadModel(row)
	owner, e := s.q.AssetOwner(ctx, row.OwnerId)
	if e != nil {
		return result, e
	}
	result.Owner = domain.User{ID: owner.ID, Email: owner.Email, Name: owner.Name, ProfileImagePath: owner.ProfileImagePath, AvatarColor: owner.AvatarColor, ProfileChangedAt: owner.ProfileChangedAt, ProfileChangedText: owner.ProfileChangedText}
	exif, e := s.q.AssetEXIF(ctx, id)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		return result, e
	}
	if e == nil {
		result.EXIF = assetEXIFModel(exif)
		if len(detail.WhiteBalance) > 0 {
			if err := json.Unmarshal(detail.WhiteBalance, &result.EXIF.WhiteBalance); err != nil {
				result.EXIF.WhiteBalance = nil
			}
		}
	}
	tags, e := s.q.StackTags(ctx, id)
	if e != nil {
		return result, e
	}
	result.Tags = make([]domain.Tag, 0, len(tags))
	for _, t := range tags {
		tag := tagModel(t.Tag)
		tag.CreatedText = t.CreatedText
		tag.UpdatedText = t.UpdatedText
		result.Tags = append(result.Tags, tag)
	}
	people, e := s.q.AssetPeople(ctx, sqlcgen.AssetPeopleParams{AssetId: id, OwnerId: viewerID})
	if e != nil {
		return result, e
	}
	result.People = []domain.AssetPerson{}
	seen := map[string]bool{}
	for _, p := range people {
		if seen[p.PersonGroupId] {
			continue
		}
		seen[p.PersonGroupId] = true
		person := domain.AssetPerson{ID: p.PersonGroupId, Name: p.Name, Thumbnail: p.ThumbnailPath, Hidden: p.IsHidden, Favorite: p.IsFavorite, Color: p.Color, UpdatedAt: p.UpdatedAt}
		if p.BirthDate.Valid {
			person.BirthDate = &p.BirthDate.Time
		}
		result.People = append(result.People, person)
	}
	stack, e := s.q.AssetStack(ctx, id)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		return result, e
	}
	if e == nil {
		result.Stack = &domain.AssetStack{ID: stack.ID, PrimaryID: stack.PrimaryAssetId, Count: stack.Count}
	}
	if tasks || row.OwnerId == viewerID {
		rows, e := s.q.AssetTasks(ctx, id)
		if e != nil {
			return result, e
		}
		result.Tasks = make([]domain.AssetTask, 0, len(rows))
		for _, t := range rows {
			result.Tasks = append(result.Tasks, domain.AssetTask{Name: t.TaskName, Status: t.Status, Attempts: t.Attempts, Generation: t.Generation, QueuedAt: t.QueuedAt, StartedAt: t.StartedAt, CompletedAt: t.CompletedAt, FailedAt: t.FailedAt, Error: t.ErrorMessage})
		}
	}
	return result, nil
}

// AssetFile 在 ctx 下读取 id 的 kind/edited 文件选择，备份恢复要求只作为内部标志返回。
func (s *MediaStore) AssetFile(ctx context.Context, id, kind string, edited bool) (domain.AssetFileSelection, error) {
	switch kind {
	case "original":
		r, e := s.q.AssetOriginal(ctx, sqlcgen.AssetOriginalParams{ID: id, Edited: edited})
		selection := domain.AssetFileSelection{OriginalPath: r.OriginalPath, OriginalName: r.OriginalFileName, Type: r.Type, Path: r.Path, RestoreRequired: r.RestoreRequired, BackupMetadata: r.BackupMetadata}
		if e != nil {
			return selection, databaseError(e)
		}
		var installed bool
		if e = s.pool.QueryRow(ctx, `SELECT to_regclass('public.fork_asset_version') IS NOT NULL`).Scan(&installed); e != nil {
			return selection, e
		}
		if installed {
			var logical, name string
			var isEdited bool
			e = s.pool.QueryRow(ctx, `SELECT a."originalPath",a."originalFileName",a."isEdited" FROM asset a WHERE a.id=$1::uuid AND EXISTS(SELECT 1 FROM fork_asset_version v WHERE v."assetId"=a.id AND v.current)`, id).Scan(&logical, &name, &isEdited)
			if e != nil && !errors.Is(e, pgx.ErrNoRows) {
				return selection, e
			}
			if e == nil {
				selection.OriginalPath = logical
				selection.OriginalName = name
				selection.RestoreRequired = false
				selection.BackupMetadata = nil
				selection.ContentOriginal = true
				if !isEdited {
					selection.Path = nil
				}
			}
		}
		return selection, nil
	case "video":
		r, e := s.q.AssetVideo(ctx, id)
		return domain.AssetFileSelection{OriginalPath: r.OriginalPath, OriginalName: r.OriginalFileName, Type: r.Type, Path: r.Path}, databaseError(e)
	default:
		r, e := s.q.AssetThumbnail(ctx, sqlcgen.AssetThumbnailParams{ID: id, Kind: kind, Edited: edited})
		return domain.AssetFileSelection{OriginalPath: r.OriginalPath, OriginalName: r.OriginalFileName, Type: r.Type, Path: r.Path}, databaseError(e)
	}
}

var _ ports.AssetReadStore = (*MediaStore)(nil)
