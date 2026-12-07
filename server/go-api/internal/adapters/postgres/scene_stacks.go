package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// SceneReadableIDs 在 ctx 下批量沿用普通资产读取权限；PIN 只额外开放本人锁定资产，不为管理员越权。
func (s *MediaStore) SceneReadableIDs(ctx context.Context, actor domain.Actor, ids []string) ([]string, error) {
	out, e := s.q.ShareableAlbumAssets(ctx, sqlcgen.ShareableAlbumAssetsParams{UserID: actor.User.ID, Ids: ids})
	if e != nil {
		return nil, e
	}
	if actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now()) {
		owned, e := s.q.SceneElevatedOwnerIDs(ctx, sqlcgen.SceneElevatedOwnerIDsParams{OwnerId: actor.User.ID, Column2: ids})
		if e != nil {
			return nil, e
		}
		out = append(out, owned...)
	}
	return out, nil
}

// SceneAssets 在 ctx 下读取最小状态批次，保留数据库 UUID 大小写与毫秒时间判断的独立性。
func (s *MediaStore) SceneAssets(ctx context.Context, ids []string) ([]domain.SceneAsset, error) {
	rows, e := s.q.SceneAssets(ctx, ids)
	if e != nil {
		return nil, e
	}
	out := make([]domain.SceneAsset, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.SceneAsset{ID: r.ID, OwnerID: r.OwnerId, Type: string(r.Type), Visibility: string(r.Visibility), UpdatedAt: r.UpdatedAt, Deleted: r.DeletedAt != nil, Offline: r.IsOffline, StackID: r.StackId})
	}
	return out, nil
}
