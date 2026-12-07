package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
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
