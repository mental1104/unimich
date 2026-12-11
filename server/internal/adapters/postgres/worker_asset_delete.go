package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"path/filepath"
	"strings"
	"time"
)

var _ ports.WorkerAssetDeletionStore = (*IdentityStore)(nil)

// WorkerAssetForDeletion 在 ctx 下反序列化原删除快照，保留 NULL/空 backup 的区别和 JS Number 文件大小。
func (s *IdentityStore) WorkerAssetForDeletion(ctx context.Context, id string) (*ports.WorkerDeletionAsset, error) {
	raw, err := s.queries.WorkerAssetForDeletion(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var result ports.WorkerDeletionAsset
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	// 旧受管原片已由非当前版本保留；仅最后一个路径持有者删除时回收原来的独立文件。
	// 外部图库路径始终保留，避免更改 Synology Photos 等来源。
	if result.LibraryID == nil && !result.Backup {
		var available bool
		if err = s.pool.QueryRow(ctx, `SELECT to_regclass('public.fork_asset_version') IS NOT NULL`).Scan(&available); err != nil {
			return nil, err
		}
		if available {
			var path *string
			err = s.pool.QueryRow(ctx, `SELECT a."backupOriginalPath" FROM asset a WHERE a.id=$1::uuid
 AND EXISTS(SELECT 1 FROM fork_asset_version v WHERE v."assetId"=a.id AND v.current AND v.revision>1)`, id).Scan(&path)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
			if path != nil && filepath.IsAbs(*path) && filepath.Clean(*path) == *path {
				// upload/library 是服务端受管根；外部库因 libraryId 非空已在上方排除。
				currentRoot := strings.Split(filepath.ToSlash(result.OriginalPath), "/upload/")[0]
				if currentRoot != result.OriginalPath && (strings.HasPrefix(*path, currentRoot+"/upload/") || strings.HasPrefix(*path, currentRoot+"/library/")) {
					result.RetainedOriginalPath = *path
				}
			}
		}
	}
	return &result, nil
}

// DeleteWorkerStack 在 ctx 下独立删除 id，保持原重复删除不报错，不在此处执行资产删除。
func (s *IdentityStore) DeleteWorkerStack(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.DeleteWorkerDeletionStack(ctx, id))
}

// PromoteWorkerStack 更新 id 的封面；零行更新返回原 Kysely NoResultError 文本。
func (s *IdentityStore) PromoteWorkerStack(ctx context.Context, id, primary string) error {
	n, err := s.queries.PromoteWorkerDeletionStack(ctx, sqlcgen.PromoteWorkerDeletionStackParams{StackID: id, PrimaryID: primary})
	if err != nil {
		return workerStoreFailure(err)
	}
	if n == 0 {
		return errors.New("no result")
	}
	return nil
}

// RemoveWorkerAsset 在 ctx 下删除精确 id，FK 和审计仍由当前数据库维护，不额外开事务。
func (s *IdentityStore) RemoveWorkerAsset(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.RemoveWorkerDeletionAsset(ctx, id))
}

// DecrementWorkerAssetUsage 将 size 按原 JS Number 取负并生成十进制文本，更新有效 owner 和 now。
// ctx 取消/数值编码/数据库错误返回调用方，不回滚先前资产删除。
func (s *IdentityStore) DecrementWorkerAssetUsage(ctx context.Context, owner string, size float64, now time.Time) error {
	delta, err := json.Marshal(-size)
	if err != nil {
		return err
	}
	return workerStoreFailure(s.queries.DecrementWorkerDeletionUsage(ctx, sqlcgen.DecrementWorkerDeletionUsageParams{Delta: string(delta), UpdatedAt: now, OwnerID: owner}))
}

// WorkerMotionReferences 在 ctx 下统计全部 motion 引用，不排除软删除或不同用户的引用。
func (s *IdentityStore) WorkerMotionReferences(ctx context.Context, motion string) (int64, error) {
	n, err := s.queries.WorkerDeletionMotionReferences(ctx, motion)
	return n, workerStoreFailure(err)
}

// ClearWorkerOriginalMoves 在 ctx 下执行原 AssetDelete 第二个监听器，只清理 original 历史。
func (s *IdentityStore) ClearWorkerOriginalMoves(ctx context.Context, asset string) error {
	return workerStoreFailure(s.queries.ClearWorkerDeletionOriginalMoves(ctx, asset))
}

// WorkerRetainedOriginalInUse 在删除登记后重新检查路径引用，覆盖两个持有者同时删除的情况。
func (s *IdentityStore) WorkerRetainedOriginalInUse(ctx context.Context, path string) (bool, error) {
	var used bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM asset WHERE "originalPath"=$1 OR "backupOriginalPath"=$1)`, path).Scan(&used)
	return used, err
}
