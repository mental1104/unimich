package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// activityModel 将 a/u 与原 JSON profileChangedText 转为领域对象；用户敏感字段仍只允许传输层公开投影输出。
func activityModel(a sqlcgen.Activity, u sqlcgen.User, profileChangedText string) domain.Activity {
	return domain.Activity{ProfileChangedText: profileChangedText, ID: a.ID, AssetID: a.AssetId, Comment: a.Comment, CreatedAt: a.CreatedAt, Liked: a.IsLiked, User: userModel(u)}
}

// Activities 在 ctx 下执行 query 的明确过滤，保留空列表而非 null。
func (s *MediaStore) Activities(ctx context.Context, query domain.ActivityQuery) ([]domain.Activity, error) {
	rows, e := s.q.SearchActivities(ctx, sqlcgen.SearchActivitiesParams{AlbumID: query.AlbumID, AssetID: query.AssetID, UserID: query.UserID, AlbumOnly: query.AlbumOnly, Liked: query.Liked})
	result := make([]domain.Activity, 0, len(rows))
	for _, row := range rows {
		result = append(result, activityModel(row.Activity, row.User, row.ProfileChangedText))
	}
	return result, e
}

// CanCreateActivity 在 ctx 下检查 albumID/userID，不将管理员身份当成资源成员权限。
func (s *MediaStore) CanCreateActivity(ctx context.Context, albumID, userID string) (bool, error) {
	return s.q.CanCreateActivity(ctx, sqlcgen.CanCreateActivityParams{AlbumID: albumID, UserID: userID})
}

// CanDeleteActivity 在 ctx 下检查 id/userID，作者离开相簿后仍保留原删除权限。
func (s *MediaStore) CanDeleteActivity(ctx context.Context, id, userID string) (bool, error) {
	return s.q.CanDeleteActivity(ctx, sqlcgen.CanDeleteActivityParams{ID: id, UserID: userID})
}

// CreateActivity 在 ctx 下保存 userID/input，再加载响应；沿用源的非事务阶段，不伪装原子读取。
func (s *MediaStore) CreateActivity(ctx context.Context, userID string, input domain.ActivityCreate) (domain.Activity, error) {
	id, e := s.q.InsertActivity(ctx, sqlcgen.InsertActivityParams{AlbumID: input.AlbumID, UserID: userID, AssetID: input.AssetID, Comment: input.Comment, Liked: input.Liked})
	if e != nil {
		return domain.Activity{}, e
	}
	row, e := s.q.ActivityByID(ctx, id)
	return activityModel(row.Activity, row.User, row.ProfileChangedText), e
}

// DeleteActivity 在 ctx 下删除 id；相簿及资产不受影响。
func (s *MediaStore) DeleteActivity(ctx context.Context, id string) error {
	return s.q.DeleteActivity(ctx, id)
}

// ActivityStatistics 在 ctx 下统计 albumID/assetID，过滤语义由独立固定查询定义。
func (s *MediaStore) ActivityStatistics(ctx context.Context, albumID string, assetID *string) (domain.ActivityStatistics, error) {
	row, e := s.q.ActivityStatistics(ctx, sqlcgen.ActivityStatisticsParams{AlbumID: albumID, AssetID: assetID})
	return domain.ActivityStatistics{Comments: row.Comments, Likes: row.Likes}, e
}
