package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// MutableAssetIDs 在 ctx 下读取 userID 对 ids 的写权限，elevated 不扩大他人资源范围。
func (s *MediaStore) MutableAssetIDs(ctx context.Context, userID string, ids []string, elevated bool) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	return s.q.MutableAssetIDs(ctx, sqlcgen.MutableAssetIDsParams{UserID: userID, Ids: ids, Elevated: elevated})
}

// TrashAssets 在 ctx 下更新 userID 的 ids 状态，force 不触发任何本地文件删除。
func (s *MediaStore) TrashAssets(ctx context.Context, userID string, ids []string, force bool) error {
	if len(ids) == 0 {
		return nil
	}
	status := sqlcgen.AssetsStatusEnumTrashed
	if force {
		status = sqlcgen.AssetsStatusEnumDeleted
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// 同组删除按固定顺序串行化，避免并发删除选中已进回收站的封面。
	if _, err = tx.Exec(ctx, `SELECT s.id FROM stack s WHERE s."ownerId"=$1 AND s.id IN (
 SELECT "stackId" FROM asset WHERE "ownerId"=$1 AND id=ANY($2::uuid[])) ORDER BY s.id FOR UPDATE`, userID, ids); err != nil {
		return err
	}
	if err = s.q.WithTx(tx).TrashAssets(ctx, sqlcgen.TrashAssetsParams{UserID: userID, Ids: ids, Status: status}); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE stack s SET "primaryAssetId"=candidate.id
 FROM (SELECT DISTINCT ON (a."stackId") a."stackId", a.id
 FROM asset a JOIN stack st ON st.id=a."stackId"
 WHERE st."ownerId"=$1 AND st."primaryAssetId"=ANY($2::uuid[]) AND a."ownerId"=$1
 AND a."deletedAt" IS NULL AND a.visibility IN ('timeline','archive')
 ORDER BY a."stackId", (a.visibility='timeline') DESC,a."createdAt",a.id) candidate
 WHERE s.id=candidate."stackId" AND s."ownerId"=$1 AND s."primaryAssetId"=ANY($2::uuid[])`, userID, ids); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, rememberBackupDeletion, userID, ids); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RestoreAssets 在 ctx 下只恢复 userID 的 trashed ids，返回受影响行数而非输入长度。
func (s *MediaStore) RestoreAssets(ctx context.Context, userID string, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return s.q.RestoreAssets(ctx, sqlcgen.RestoreAssetsParams{UserID: userID, Ids: ids})
}

// RestoreTrash 在 ctx 下仅恢复 userID 的整个回收站，已标 deleted 的记录保持原状态。
func (s *MediaStore) RestoreTrash(ctx context.Context, userID string) (int64, error) {
	return s.q.RestoreTrash(ctx, userID)
}

// EmptyTrash 在 ctx 下只标记 userID 的 trashed 记录，实际清理由原 worker 处理。
func (s *MediaStore) EmptyTrash(ctx context.Context, userID string) (int64, error) {
	return s.q.EmptyAssetTrash(ctx, userID)
}

var _ ports.AssetLifecycleStore = (*MediaStore)(nil)
