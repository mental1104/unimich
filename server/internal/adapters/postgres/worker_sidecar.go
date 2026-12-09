package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"iter"
)

// WorkerSidecarAssets 在 ctx 下流式执行原无排序 SELECT；force 不过滤删除、隐藏或未提取的资产。
// 提前停止迭代关闭 rows，普通 SQL/读行错误只产出一次；不使用收集整库的 sqlc :many。
func (s *IdentityStore) WorkerSidecarAssets(ctx context.Context, force bool) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		query := `SELECT a.id FROM asset a`
		if !force {
			query += ` WHERE NOT EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='sidecar')`
		}
		rows, err := s.pool.Query(ctx, query)
		if err != nil {
			yield("", workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				yield("", workerStoreFailure(err))
				return
			}
			if !yield(id, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield("", workerStoreFailure(err))
		}
	}
}

// WorkerSidecarAsset 在 ctx 下读取 id；缺失返回 nil，JSON 仅表示原查询快照，不修改数据库。
func (s *IdentityStore) WorkerSidecarAsset(ctx context.Context, id string) (*ports.WorkerSidecarAsset, error) {
	raw, err := s.queries.WorkerSidecarAsset(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var asset ports.WorkerSidecarAsset
	if err := json.Unmarshal(raw, &asset); err != nil {
		return nil, err
	}
	return &asset, nil
}

// SaveWorkerSidecar 在 ctx 下复用原路径 upsert 查询；只更新 path，不改编辑/透明等标记。
func (s *IdentityStore) SaveWorkerSidecar(ctx context.Context, id, path string) error {
	return workerStoreFailure(s.queries.SaveCopiedSidecar(ctx, sqlcgen.SaveCopiedSidecarParams{AssetId: id, Path: path}))
}

// DeleteWorkerSidecars 在 ctx 下删除 id 的全部侧车引用，保留其他类型与文件实体。
func (s *IdentityStore) DeleteWorkerSidecars(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.DeleteWorkerSidecars(ctx, id))
}
