package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
)

// StartHLS 仅为有完整分帧信息的视频创建租约，唯一键确保同一请求只有一个 worker 接管。
func (s *WorkerHLSStore) StartHLS(ctx context.Context, id, asset string) (domain.HLSStream, string, int, *int, error) {
	stream, err := (&MediaStore{q: s.queries}).HLSMetadata(ctx, asset, "")
	if err != nil {
		return stream, "", 0, nil, err
	}
	var path string
	var video int
	var audio *int
	err = s.pool.QueryRow(ctx, `WITH source AS (
 SELECT a.id,a."originalPath",v.index AS video,au.index AS audio FROM asset a
 JOIN asset_video v ON v."assetId"=a.id LEFT JOIN asset_audio au ON au."assetId"=a.id
 WHERE a.id=$2 AND a.type='VIDEO'
 ), lease AS (
 INSERT INTO video_stream_session(id,"assetId","expiresAt")
 SELECT $1,id,now()+interval '30 minutes' FROM source CROSS JOIN (SELECT pg_advisory_xact_lock(hashtextextended($1::uuid::text,731))) guard RETURNING "assetId")
 SELECT "originalPath",video,audio FROM source JOIN lease ON source.id=lease."assetId"`, id, asset).Scan(&path, &video, &audio)
	return stream, path, video, audio, err
}

func (s *WorkerHLSStore) RenewHLS(ctx context.Context, id, asset string) error {
	r, err := s.pool.Exec(ctx, `UPDATE video_stream_session SET "expiresAt"=now()+interval '30 minutes' WHERE id=$1 AND "assetId"=$2 AND "expiresAt">now()`, id, asset)
	if err == nil && r.RowsAffected() != 1 {
		return errors.New("HLS lease expired")
	}
	return err
}

// WithUnleasedHLS 与创建路径共享同一会话锁。所有仍有数据库记录的目录交给原租约清理。
func (s *WorkerHLSStore) WithUnleasedHLS(ctx context.Context, id string, remove func() error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 731))", id); err != nil {
		return err
	}
	var leased bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM video_stream_session WHERE id=$1)", id).Scan(&leased); err != nil || leased {
		return err
	}
	return remove()
}
