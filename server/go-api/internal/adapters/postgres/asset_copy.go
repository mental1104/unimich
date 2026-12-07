package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// AssetCopyState 在 ctx 下读取原复制字段，不把其他 EXIF 或原片内容载入应用内存。
func (s *MediaStore) AssetCopyState(ctx context.Context, id string) (domain.AssetCopyState, error) {
	row, e := s.q.AssetCopyState(ctx, id)
	return domain.AssetCopyState{ID: row.ID, Type: row.Type, OriginalPath: row.OriginalPath, StackID: row.StackId, Favorite: row.IsFavorite, SidecarPath: row.SidecarPath}, databaseError(e)
}

// CopyAssetAlbums 在 ctx 下合并 sourceID 到 targetID 的相册关联，原冲突不更新已有行。
func (s *MediaStore) CopyAssetAlbums(ctx context.Context, sourceID, targetID string) error {
	return s.q.CopyAssetAlbums(ctx, sqlcgen.CopyAssetAlbumsParams{SourceID: sourceID, TargetID: targetID})
}

// CopyAssetShares 在 ctx 下合并 sourceID 到 targetID 的直接分享关系。
func (s *MediaStore) CopyAssetShares(ctx context.Context, sourceID, targetID string) error {
	return s.q.CopyAssetShares(ctx, sqlcgen.CopyAssetSharesParams{SourceID: sourceID, TargetID: targetID})
}

// MergeCopiedStack 在 ctx 下移动 sourceID 堆叠的全部成员到 targetID；不合并事务或过滤软删成员。
func (s *MediaStore) MergeCopiedStack(ctx context.Context, sourceID, targetID string) error {
	return s.q.MergeCopiedStack(ctx, sqlcgen.MergeCopiedStackParams{SourceID: sourceID, TargetID: targetID})
}

// DeleteCopiedStack 在 ctx 下删除 id，按原 FK 行为清空资产的堆叠引用。
func (s *MediaStore) DeleteCopiedStack(ctx context.Context, id string) error {
	return s.q.DeleteCopiedStack(ctx, id)
}

// AssignCopiedStack 在 ctx 下设置 assetID 的 stackID，不改变其他资料字段。
func (s *MediaStore) AssignCopiedStack(ctx context.Context, assetID, stackID string) error {
	return s.q.AssignCopiedStack(ctx, sqlcgen.AssignCopiedStackParams{AssetID: assetID, StackID: stackID})
}

// CopyAssetFavorite 在 ctx 下写 targetID 的 value，触发器和更新事件账本沿用原数据库。
func (s *MediaStore) CopyAssetFavorite(ctx context.Context, targetID string, value bool) error {
	return s.q.CopyAssetFavorite(ctx, sqlcgen.CopyAssetFavoriteParams{ID: targetID, IsFavorite: value})
}

// SaveCopiedSidecar 在 ctx 下按原唯一键保存 assetID/path，仅更新目标 sidecar 记录。
func (s *MediaStore) SaveCopiedSidecar(ctx context.Context, assetID, path string) error {
	return s.q.SaveCopiedSidecar(ctx, sqlcgen.SaveCopiedSidecarParams{AssetId: assetID, Path: path})
}

// UnlinkAllOAuthAccounts 在 ctx 下按原管理操作清空所有用户 OAuth ID，不改会话或其他认证字段。
func (s *IdentityStore) UnlinkAllOAuthAccounts(ctx context.Context) error {
	return s.queries.UnlinkAllOAuthAccounts(ctx)
}
