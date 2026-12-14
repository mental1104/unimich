package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

// workerMetadataJSON 对sqlc未知聚合类型保留真实JSON，避免把pgx字节切片再次编码成base64。
func workerMetadataJSON(value any) (json.RawMessage, error) {
	switch v := value.(type) {
	case []byte:
		return v, nil
	case json.RawMessage:
		return v, nil
	case string:
		return json.RawMessage(v), nil
	default:
		return json.Marshal(v)
	}
}

// WorkerMetadataAsset 在ctx下读取原用户内连接快照；缺失返回nil，其他错误保留失败语义。
func (s *IdentityStore) WorkerMetadataAsset(ctx context.Context, id string) (*ports.WorkerMetadataAsset, error) {
	row, e := s.queries.WorkerMetadataAsset(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, workerStoreFailure(e)
	}
	out := &ports.WorkerMetadataAsset{WhiteBalanceSource: row.WbSource, ID: row.ID, OwnerID: row.OwnerId, ClusterGroupID: row.ClusterGroupId, Type: row.Type, OriginalPath: row.OriginalPath, OriginalFileName: row.OriginalFileName, LocalDateTime: row.LocalDateTime, FileCreatedAt: row.FileCreatedAt, FileModifiedAt: row.FileModifiedAt.Truncate(time.Millisecond), Width: row.Width, Height: row.Height, IsEdited: row.IsEdited, IsExternal: row.IsExternal, LibraryID: row.LibraryId, LivePhotoVideoID: row.LivePhotoVideoId, BackupChecksum: row.BackupChecksum, BackupMetadata: row.BackupMetadata}
	if row.IsRaw != nil {
		out.IsRaw = *row.IsRaw
	}
	files, e := workerMetadataJSON(row.Files)
	if e != nil {
		return nil, e
	}
	if e = json.Unmarshal(files, &out.Files); e != nil {
		return nil, e
	}
	out.CaptureRevision = row.CaptureRevision
	out.Faces, e = workerMetadataJSON(row.Faces)
	return out, e
}

// WorkerMetadataOriginal 在ctx下复用原离线筛选与可信来源快照选择，不读取实际文件。
func (s *IdentityStore) WorkerMetadataOriginal(ctx context.Context, id string) (string, []byte, error) {
	row, e := s.queries.WorkerMetadataOriginal(ctx, id)
	return row.Path, row.BackupMetadata, workerStoreFailure(e)
}

// WorkerMetadataSavedDate 在ctx下仅返回锁定拍摄日期；无EXIF或无锁都返回nil。
func (s *IdentityStore) WorkerMetadataSavedDate(ctx context.Context, id string) (*ports.WorkerMetadataSavedDate, error) {
	row, e := s.queries.WorkerMetadataSavedDate(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, workerStoreFailure(e)
	}
	return &ports.WorkerMetadataSavedDate{DateTimeOriginal: row.DateTimeOriginal, TimeZone: row.TimeZone, GeoFill: row.GeoFill}, nil
}

// SaveWorkerMetadataAsset 在ctx下独立提交原资产时间/时长/可选尺寸，不把EXIF失败伪装成整任务回滚。
func (s *IdentityStore) SaveWorkerMetadataAsset(ctx context.Context, value ports.WorkerMetadataAssetUpdate) error {
	return workerStoreFailure(s.queries.SaveWorkerMetadataAsset(ctx, sqlcgen.SaveWorkerMetadataAssetParams{
		ID: value.ID, Duration: value.Duration, Modified: value.ModifiedAt,
		PreviousCreated: value.PreviousCreated, PreviousLocal: value.PreviousLocal, KeepCapture: value.KeepCapture,
		LocalDate: value.Dates.LocalDateTime, OriginalDate: value.Dates.DateTimeOriginal, Zone: value.Dates.TimeZone,
		SetWidth: value.SetWidth, Width: value.Width, SetHeight: value.SetHeight, Height: value.Height,
	}))
}

// SaveWorkerMetadataExif 在ctx下执行原单条多表CTE；nil流参数表示不更新该表，不删除旧流。
func (s *IdentityStore) SaveWorkerMetadataExif(ctx context.Context, exif, audio, video, keyframes json.RawMessage) error {
	return workerStoreFailure(s.queries.SaveWorkerMetadataExif(ctx, sqlcgen.SaveWorkerMetadataExifParams{Exif: exif, Audio: audio, Video: video, Keyframes: keyframes}))
}

// WorkerMetadataTagList 在ctx下重读原持久化标签，缺失等价原asset?.tags??[]。
func (s *IdentityStore) WorkerMetadataTagList(ctx context.Context, id string) ([]string, error) {
	rows, e := s.queries.WorkerMetadataTagList(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		return []string{}, nil
	}
	return rows, workerStoreFailure(e)
}

// ReplaceWorkerMetadataTags 在ctx事务内替换关联，失败恢复此前关联；标签本身已由原逐项upsert独立提交。
func (s *IdentityStore) ReplaceWorkerMetadataTags(ctx context.Context, id string, tags []string) error {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return workerStoreFailure(e)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)
	if e = q.DeleteWorkerMetadataTags(ctx, id); e != nil {
		return workerStoreFailure(e)
	}
	if len(tags) > 0 {
		if e = q.InsertWorkerMetadataTags(ctx, sqlcgen.InsertWorkerMetadataTagsParams{ID: id, Tags: tags}); e != nil {
			return workerStoreFailure(e)
		}
	}
	return workerStoreFailure(tx.Commit(ctx))
}

// SkipWorkerMetadataTask 在ctx下只跳过已有metadata账本，保留attempts/generation/startedAt。
func (s *IdentityStore) SkipWorkerMetadataTask(ctx context.Context, id string, now time.Time) error {
	return workerStoreFailure(s.queries.SkipWorkerMetadataTask(ctx, sqlcgen.SkipWorkerMetadataTaskParams{ID: id, Now: now}))
}

// SaveWorkerMetadataLegacyCompletion 在ctx下先写原旧状态表，后续完整阶段更新与事件失败不回滚此步。
func (s *IdentityStore) SaveWorkerMetadataLegacyCompletion(ctx context.Context, id string, now time.Time) error {
	return workerStoreFailure(s.queries.SaveWorkerMetadataLegacyCompletion(ctx, sqlcgen.SaveWorkerMetadataLegacyCompletionParams{ID: id, Now: now}))
}

// CompleteWorkerMetadataTask 在ctx下更新已有metadata账本，完成后才允许原AssetMetadataExtracted事件派发。
func (s *IdentityStore) CompleteWorkerMetadataTask(ctx context.Context, id string, now time.Time, revision string, snapshot []byte) error {
	args := sqlcgen.CompleteWorkerMetadataTaskParams{ID: id, Now: now}
	if revision == "" {
		return workerStoreFailure(s.queries.CompleteWorkerMetadataTask(ctx, args))
	}
	return workerStoreFailure(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := sqlcgen.New(tx).CompleteWorkerMetadataTask(ctx, args); err != nil {
			return err
		}
		enqueueCaptureAfterMetadata(ctx, tx, id, revision, snapshot)
		return nil
	}))
}
