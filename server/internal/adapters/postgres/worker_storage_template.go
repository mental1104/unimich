package postgres

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"iter"
	"time"
)

// WorkerStorageTemplateStore 持有原 420 会话锁及进程本地门，业务查询借用独立连接。
type WorkerStorageTemplateStore struct {
	*IdentityStore
	gate chan struct{}
}

// NewWorkerStorageTemplateStore 要求至少三个连接，兼容候选流、会话锁及独立业务写入同时存在。
func NewWorkerStorageTemplateStore(pool *pgxpool.Pool) (*WorkerStorageTemplateStore, error) {
	if pool == nil || pool.Config().MaxConns < 3 {
		return nil, errors.New("storage template worker requires three database connections")
	}
	return &WorkerStorageTemplateStore{NewIdentityStore(pool), make(chan struct{}, 1)}, nil
}

// WithWorkerStorageTemplateLock 在 ctx 下取得原 420 锁，独立超时释放；不明状态连接同步脱池关闭。
func (s *WorkerStorageTemplateStore) WithWorkerStorageTemplateLock(ctx context.Context, callback func() error) (err error) {
	if err = ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.gate <- struct{}{}:
	}
	defer func() { <-s.gate }()
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer connection.Release()
	q := sqlcgen.New(connection)
	if err = q.LockWorkerStorageTemplate(ctx); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Hijack().Close(cleanup)
		return workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if releaseErr := q.UnlockWorkerStorageTemplate(cleanup); releaseErr != nil {
			_ = connection.Hijack().Close(cleanup)
			err = workerStoreFailure(releaseErr)
		}
	}()
	return callback()
}

// workerStorageTemplateProjection 保留原 INNER EXIF、sidecar 全部版本和未删除条件，不将缺失 EXIF 合成为空对象。
const workerStorageTemplateProjection = `SELECT jsonb_build_object('ID',a.id,'OwnerID',a."ownerId",'Type',a.type,'OriginalPath',a."originalPath",'OriginalFileName',a."originalFileName",'IsExternal',a."isExternal",'ChecksumHex',encode(a.checksum,'hex'),'FileSize',e."fileSizeInByte",'FileCreatedAt',a."fileCreatedAt",'LivePhotoVideoID',a."livePhotoVideoId",'TimeZone',e."timeZone",'Make',e.make,'Model',e.model,'LensModel',e."lensModel",'Files',coalesce((SELECT jsonb_agg(jsonb_build_object('Type',f.type,'Path',f.path,'IsEdited',f."isEdited"))FROM asset_file f WHERE f."assetId"=a.id AND f.type='sidecar'),'[]'::jsonb)) FROM asset a JOIN asset_exif e ON e."assetId"=a.id WHERE a."deletedAt" IS NULL`

// workerStorageTemplateDecode 从原 JSON 数值解码 JS number 语义，checksum 从 hex 还原原 bytea，不更换算法。
func workerStorageTemplateDecode(raw []byte) (ports.WorkerStorageTemplateAsset, error) {
	var value struct {
		ports.WorkerStorageTemplateAsset
		ChecksumHex string
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return value.WorkerStorageTemplateAsset, err
	}
	hash, err := hex.DecodeString(value.ChecksumHex)
	value.Checksum = hash
	return value.WorkerStorageTemplateAsset, err
}

// WorkerStorageTemplateAsset 在 ctx 下读取原单项快照，显式 includeHidden 只影响 hidden，不放行软删除或缺失 EXIF。
func (s *WorkerStorageTemplateStore) WorkerStorageTemplateAsset(ctx context.Context, id string, includeHidden bool) (*ports.WorkerStorageTemplateAsset, error) {
	query := workerStorageTemplateProjection + ` AND a.id=$1`
	if !includeHidden {
		query += ` AND a.visibility!='hidden'`
	}
	var raw []byte
	err := s.pool.QueryRow(ctx, query, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	asset, err := workerStorageTemplateDecode(raw)
	return &asset, err
}

// WorkerStorageTemplateAssets 在 ctx 下流式读取原未隐藏候选，不加载整表或加入新排序；提前停止即关闭查询。
func (s *WorkerStorageTemplateStore) WorkerStorageTemplateAssets(ctx context.Context) iter.Seq2[ports.WorkerStorageTemplateAsset, error] {
	return func(yield func(ports.WorkerStorageTemplateAsset, error) bool) {
		rows, err := s.pool.Query(ctx, workerStorageTemplateProjection+` AND a.visibility!='hidden'`)
		if err != nil {
			yield(ports.WorkerStorageTemplateAsset{}, workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var raw []byte
			if err = rows.Scan(&raw); err != nil {
				yield(ports.WorkerStorageTemplateAsset{}, workerStoreFailure(err))
				return
			}
			asset, err := workerStorageTemplateDecode(raw)
			if err != nil {
				yield(asset, err)
				return
			}
			if !yield(asset, nil) {
				return
			}
		}
		if err = rows.Err(); err != nil {
			yield(ports.WorkerStorageTemplateAsset{}, workerStoreFailure(err))
		}
	}
}

// WorkerStorageTemplateUserLabel 按原 get 排除已删用户，缺失/NULL 标签返回 nil，空标签仍由业务回退 owner。
func (s *WorkerStorageTemplateStore) WorkerStorageTemplateUserLabel(ctx context.Context, id string) (*string, error) {
	v, err := s.queries.WorkerStorageTemplateUserLabel(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return v, workerStoreFailure(err)
}

// WorkerStorageTemplateUserLabels 按原 getList 读取未删用户；每个 ID 唯一，保留 NULL 与空标签。
func (s *WorkerStorageTemplateStore) WorkerStorageTemplateUserLabels(ctx context.Context) (map[string]*string, error) {
	rows, err := s.queries.WorkerStorageTemplateUserLabels(ctx)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	v := make(map[string]*string, len(rows))
	for _, row := range rows {
		v[row.ID] = row.StorageLabel
	}
	return v, nil
}

// WorkerStorageTemplateAlbum 返回原可访问的最新相簿；缺失并非错误，不擅自查询运动视频的相簿。
func (s *WorkerStorageTemplateStore) WorkerStorageTemplateAlbum(ctx context.Context, owner, id string) (*ports.WorkerStorageTemplateAlbum, error) {
	v, err := s.queries.WorkerStorageTemplateAlbum(ctx, sqlcgen.WorkerStorageTemplateAlbumParams{AssetID: id, OwnerID: owner})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	return &ports.WorkerStorageTemplateAlbum{ID: v.ID, Name: v.AlbumName}, nil
}

// WorkerStorageTemplateAlbumDates 保留原 UTC 日历日期投影，缺失 metadata 返回两个 NULL。
func (s *WorkerStorageTemplateStore) WorkerStorageTemplateAlbumDates(ctx context.Context, id string) (*time.Time, *time.Time, error) {
	v, err := s.queries.WorkerStorageTemplateAlbumDates(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, workerStoreFailure(err)
	}
	return &v.StartDate, &v.EndDate, nil
}

// CleanWorkerStorageTemplateHistory 独立提交原批量 original 孤儿日志清理，SQL 失败传播且不开始移动。
func (s *WorkerStorageTemplateStore) CleanWorkerStorageTemplateHistory(ctx context.Context) error {
	return workerStoreFailure(s.queries.CleanWorkerStorageTemplateHistory(ctx))
}

// CleanWorkerStorageTemplateHistorySingle 在 AssetDelete 边界只删当前资产 original 日志。
func (s *WorkerStorageTemplateStore) CleanWorkerStorageTemplateHistorySingle(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.CleanWorkerStorageTemplateHistorySingle(ctx, id))
}

// SaveWorkerStorageTemplatePath 分别提交原片 UPDATE 和 sidecar 未编辑 upsert，触发器与约束保持原状。
func (s *WorkerStorageTemplateStore) SaveWorkerStorageTemplatePath(ctx context.Context, id, kind, path string) error {
	if kind == "sidecar" {
		return s.SaveWorkerMigrationAssetPath(ctx, id, kind, path)
	}
	if kind != "original" {
		return errors.New("unsupported storage template path type")
	}
	_, err := s.queries.SaveWorkerStorageTemplateOriginal(ctx, sqlcgen.SaveWorkerStorageTemplateOriginalParams{ID: id, Path: path})
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("no result")
	}
	return workerStoreFailure(err)
}
