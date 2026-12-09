package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"iter"
	"time"
)

// WorkerSmartSearchStore 借用共享池与模型维数锁状态，不创建第二套与配置钩子脱节的锁。
type WorkerSmartSearchStore struct {
	*IdentityStore
	vectorExtension string
	waitDimension   func(context.Context) error
	resetProbes     func()
}

// NewWorkerSmartSearchStore 借用 pool，vectorExtension 限于原 vector/vchord；waitDimension 仅在原本地 512 锁 busy 时等待。
// resetProbes 在重置第二个事务提交后同步将共享 CLIP probes 设回 1，不启动或修改数据库。
func NewWorkerSmartSearchStore(pool *pgxpool.Pool, vectorExtension string, waitDimension func(context.Context) error, resetProbes func()) (*WorkerSmartSearchStore, error) {
	if pool == nil || waitDimension == nil || resetProbes == nil || (vectorExtension != "vector" && vectorExtension != "vchord") {
		return nil, errors.New("invalid worker smart search store dependencies")
	}
	return &WorkerSmartSearchStore{NewIdentityStore(pool), vectorExtension, waitDimension, resetProbes}, nil
}

// WorkerSmartSearchAssets 在 ctx 下保留原 assetsWithPreviews JOIN，locked 可入队，force 只取消 embedding 排除条件。
func (s *WorkerSmartSearchStore) WorkerSmartSearchAssets(ctx context.Context, force bool) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		query := `SELECT a.id FROM asset a JOIN asset_job_status js ON js."assetId"=a.id WHERE a.visibility<>'hidden' AND a."deletedAt" IS NULL AND EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview')`
		if !force {
			query += ` AND NOT EXISTS(SELECT 1 FROM smart_search ss WHERE ss."assetId"=a.id)`
		}
		rows, err := s.pool.Query(ctx, query)
		if err != nil {
			yield("", workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				yield("", workerStoreFailure(err))
				return
			}
			if !yield(id, nil) {
				return
			}
		}
		if err = rows.Err(); err != nil {
			yield("", workerStoreFailure(err))
		}
	}
}

// WorkerSmartSearchAsset 读取 id 的原快照；缺失返回 nil，SQL/解码错误传播。
func (s *WorkerSmartSearchStore) WorkerSmartSearchAsset(ctx context.Context, id string) (*ports.WorkerSmartSearchAsset, error) {
	raw, err := s.queries.WorkerSmartSearchAsset(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var asset ports.WorkerSmartSearchAsset
	if err = json.Unmarshal(raw, &asset); err != nil {
		return nil, err
	}
	return &asset, nil
}

// WaitWorkerSmartSearchDimension 委托同角色共享 512 锁的 isBusy/wait；ctx 取消应终止等待，不额外取得数据库锁。
func (s *WorkerSmartSearchStore) WaitWorkerSmartSearchDimension(ctx context.Context) error {
	return s.waitDimension(ctx)
}

// UpsertWorkerSmartSearch 提交真实 vector 文本，维数/约束错误由 PostgreSQL 判定，不在 Go 中重新编码。
func (s *WorkerSmartSearchStore) UpsertWorkerSmartSearch(ctx context.Context, id, embedding string) error {
	return workerStoreFailure(s.queries.UpsertWorkerSmartSearch(ctx, sqlcgen.UpsertWorkerSmartSearchParams{AssetId: id, Column2: embedding}))
}

// QueueWorkerSmartSearchTasks 在 ctx 下先提交 ids 的阶段账本，now 已由调用方截断至毫秒。
func (s *WorkerSmartSearchStore) QueueWorkerSmartSearchTasks(ctx context.Context, ids []string, now time.Time) error {
	return workerStoreFailure(s.queries.QueueWorkerSmartSearchTasks(ctx, sqlcgen.QueueWorkerSmartSearchTasksParams{Ids: ids, Now: now}))
}

// FailWorkerSmartSearchTask 保留原 queueAll 的单项失败账本；调用方可尽力处理错误，不修改其他批次。
func (s *WorkerSmartSearchStore) FailWorkerSmartSearchTask(ctx context.Context, id string, cause error) error {
	return s.FailWorkerTask(ctx, domain.WorkerTaskRef{AssetID: id, Stage: "smart-search"}, cause, false)
}

// dimensionTransaction 在 ctx 下执行本次固定 statements；失败/取消后使用独立清理 context 回滚连接。
func (s *WorkerSmartSearchStore) dimensionTransaction(ctx context.Context, statements []string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	for _, statement := range statements {
		if _, err = tx.Exec(ctx, statement); err != nil {
			return workerStoreFailure(err)
		}
	}
	return workerStoreFailure(tx.Commit(ctx))
}

// ResetWorkerSmartSearchDimension 保留原两个事务：先清向量/加临时长度约束，再替换维数和索引，最后独立 VACUUM。
// 第一事务已提交后第二事务失败不会恢复旧向量；仅在隔离数据或获授权的原配置生命周期中调用。
func (s *WorkerSmartSearchStore) ResetWorkerSmartSearchDimension(ctx context.Context, size int) error {
	if size < 1 || size > 65536 {
		return fmt.Errorf("Invalid CLIP dimension size: %d", size)
	}
	if err := s.dimensionTransaction(ctx, []string{`DELETE FROM smart_search`, `ALTER TABLE smart_search DROP CONSTRAINT IF EXISTS dim_size_constraint`, fmt.Sprintf(`ALTER TABLE smart_search ADD CONSTRAINT dim_size_constraint CHECK(array_length(embedding::real[],1)=%d)`, size)}); err != nil {
		return err
	}
	index := `CREATE INDEX IF NOT EXISTS clip_index ON smart_search USING hnsw(embedding vector_cosine_ops) WITH(ef_construction=300,m=16)`
	if s.vectorExtension == "vchord" {
		index = `CREATE INDEX IF NOT EXISTS clip_index ON smart_search USING vchordrq(embedding vector_cosine_ops) WITH(options=$$residual_quantization = false
[build.internal]
lists = [1]
spherical_centroids = true
build_threads = 4
sampling_factor = 1024$$)`
	}
	if err := s.dimensionTransaction(ctx, []string{`DROP INDEX IF EXISTS clip_index`, fmt.Sprintf(`ALTER TABLE smart_search ALTER COLUMN embedding TYPE vector(%d)`, size), index, `ALTER TABLE smart_search DROP CONSTRAINT IF EXISTS dim_size_constraint`}); err != nil {
		return err
	}
	s.resetProbes()
	_, err := s.pool.Exec(ctx, `VACUUM ANALYZE smart_search`)
	return workerStoreFailure(err)
}
