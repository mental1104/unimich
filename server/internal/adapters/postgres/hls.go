package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// HLSMetadata 在 ctx 下读取 assetID；sessionID 非空时复用源关联/有效期条件，缺失返回 ErrNotFound。
func (s *MediaStore) HLSMetadata(ctx context.Context, assetID, sessionID string) (domain.HLSStream, error) {
	var session *string
	if sessionID != "" {
		session = &sessionID
	}
	r, e := s.q.HLSStreamMetadata(ctx, sqlcgen.HLSStreamMetadataParams{ID: assetID, SessionID: session})
	if e != nil {
		return domain.HLSStream{}, databaseError(e)
	}
	return domain.HLSStream{Width: int(r.Width), Height: int(r.Height), Rotation: int(r.Rotation), TimeBase: int(r.TimeBase), PacketCount: int(r.PacketCount), TotalDuration: int(r.TotalDuration), OutputFrames: int(r.OutputFrames)}, nil
}

// HLSActiveSession 在 ctx 下只返回 sessionID 的未过期记录，沿用源 getSession 的过期过滤。
func (s *MediaStore) HLSActiveSession(ctx context.Context, sessionID string) (domain.HLSSession, error) {
	r, e := s.q.HLSActiveSession(ctx, sessionID)
	if e != nil {
		return domain.HLSSession{}, databaseError(e)
	}
	return domain.HLSSession{ID: r.ID, AssetID: r.AssetId, ExpiresAt: r.ExpiresAt}, nil
}

// HLSOriginalRate 仅为本人拥有、已索引且关键帧严格对齐的原始文件开放无转码档。
func (s *MediaStore) HLSOriginalRate(ctx context.Context, id, owner string) (int, error) {
	var rate int
	err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT v.bitrate+au.bitrate
 FROM asset a JOIN asset_video v ON v."assetId"=a.id JOIN asset_audio au ON au."assetId"=a.id
 JOIN asset_exif e ON e."assetId"=a.id JOIN asset_keyframe k ON k."assetId"=a.id
 WHERE a.id=$1 AND a."ownerId"=$2 AND a."deletedAt" IS NULL AND NOT a."isOffline"
 AND e.model='DJI OsmoPocket3' AND e."exifImageWidth"=3840 AND e."exifImageHeight"=2160 AND coalesce(e.orientation,'1')='1'
 AND v."codecName"='hevc' AND v.profile=2 AND v.level=150 AND v."timeBase"=60000
 AND v."colorTransfer"=1 AND v."colorPrimaries"=1 AND v."colorMatrix"=1 AND au."codecName"='aac'
 AND v.bitrate BETWEEN 50000000 AND 150000000 AND au.bitrate BETWEEN 1 AND 1000000
 AND k."packetCount"=k."outputFrames" AND k."totalDuration"=k."packetCount"::bigint*1001
 AND cardinality(k.pts)=(k."packetCount"+29)/30
 AND NOT EXISTS (SELECT 1 FROM unnest(k.pts) WITH ORDINALITY AS f(t,n) WHERE f.t IS DISTINCT FROM (f.n-1)*30030)
 ),0)`, id, owner).Scan(&rate)
	return rate, err
}
