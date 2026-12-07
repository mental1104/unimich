package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// DownloadAssets 在 ctx 下加载 selection 的实际资产大小；nil 和空 ids 保留不同选择语义。
func (s *MediaStore) DownloadAssets(ctx context.Context, selection domain.DownloadSelection) ([]domain.DownloadAsset, error) {
	rows, e := s.q.DownloadAssets(ctx, sqlcgen.DownloadAssetsParams{Ids: selection.AssetIDs, AlbumID: selection.AlbumID, UserID: selection.UserID})
	result := make([]domain.DownloadAsset, 0, len(rows))
	for _, row := range rows {
		result = append(result, domain.DownloadAsset{ID: row.ID, Size: row.Size, MotionID: row.LivePhotoVideoId, OriginalPath: row.OriginalPath})
	}
	return result, e
}

// DownloadMotion 在 ctx 下读取 ids 的实际运动资产，空输入不发起查询。
func (s *MediaStore) DownloadMotion(ctx context.Context, ids []string) ([]domain.DownloadAsset, error) {
	if len(ids) == 0 {
		return []domain.DownloadAsset{}, nil
	}
	rows, e := s.q.DownloadMotion(ctx, ids)
	result := make([]domain.DownloadAsset, 0, len(rows))
	for _, row := range rows {
		result = append(result, domain.DownloadAsset{ID: row.ID, Size: row.Size, MotionID: row.LivePhotoVideoId, OriginalPath: row.OriginalPath})
	}
	return result, e
}

// IncludeEmbeddedVideos 在 ctx 下查询 userID 的实际下载偏好，不要求额外 user.read API Key scope。
func (s *MediaStore) IncludeEmbeddedVideos(ctx context.Context, userID string) (bool, error) {
	return s.q.IncludeEmbeddedVideos(ctx, userID)
}

// CanDownloadAlbum 在 ctx 下读取 userID 对 albumID 的成员角色，无结果按原权限规则拒绝。
func (s *MediaStore) CanDownloadAlbum(ctx context.Context, userID, albumID string) (bool, error) {
	role, e := s.q.AlbumRole(ctx, sqlcgen.AlbumRoleParams{AlbumId: albumID, UserId: userID})
	if errors.Is(e, ports.ErrNotFound) {
		return false, nil
	}
	if e != nil {
		if databaseError(e) == ports.ErrNotFound {
			return false, nil
		}
		return false, e
	}
	return role == "owner" || role == "editor" || role == "viewer", nil
}

var _ ports.DownloadStore = (*MediaStore)(nil)
