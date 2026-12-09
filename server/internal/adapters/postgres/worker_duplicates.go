package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"iter"
	"strconv"
	"time"
)

// WorkerDuplicateStore 持有进程本地门、原 1000 会话锁及借用查询池；锁与业务查询使用不同连接。
// clipProbes 读取当前索引初始化维护的值，不缓存构造时的默认 1；构造不连接或修改向量索引。
type WorkerDuplicateStore struct {
	*IdentityStore
	gate       chan struct{}
	clipProbes func() int
}

// NewWorkerDuplicateStore 借用至少两连接的 pool/clipProbes，返回角色共享实例；不启动后台任务。
func NewWorkerDuplicateStore(pool *pgxpool.Pool, clipProbes func() int) (*WorkerDuplicateStore, error) {
	if pool == nil || pool.Config().MaxConns < 2 || clipProbes == nil {
		return nil, errors.New("duplicate worker requires two database connections and index probes")
	}
	return &WorkerDuplicateStore{NewIdentityStore(pool), make(chan struct{}, 1), clipProbes}, nil
}

// WithWorkerDuplicateLock 在 ctx 下先本地串行，再持原 1000 会话锁；业务与解锁失败不伪造成功。
// 失败/不明锁连接 Hijack 后物理关闭，解锁用独立五秒清理 context，释放失败按原 finally 覆盖业务错误。
func (s *WorkerDuplicateStore) WithWorkerDuplicateLock(ctx context.Context, callback func() error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.gate <- struct{}{}:
	}
	defer func() { <-s.gate }()
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer connection.Release()
	q := sqlcgen.New(connection)
	if err := q.LockWorkerDuplicateDetection(ctx); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Hijack().Close(cleanup)
		return workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if releaseErr := q.UnlockWorkerDuplicateDetection(cleanup); releaseErr != nil {
			_ = connection.Hijack().Close(cleanup)
			err = workerStoreFailure(releaseErr)
		}
	}()
	return callback()
}

// WorkerDuplicateAssets 在 ctx 下流式保留原 JOIN/可见性/删除条件；force 只跳过状态连接，不过滤 stack。
// 提前停止立即关闭 rows；单个查询快照不会把整库候选加载到 Go 内存。
func (s *WorkerDuplicateStore) WorkerDuplicateAssets(ctx context.Context, force bool) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		query := `SELECT a.id FROM asset a JOIN smart_search ss ON ss."assetId"=a.id`
		if !force {
			query += ` JOIN asset_job_status js ON js."assetId"=a.id`
		}
		query += ` WHERE a."deletedAt" IS NULL AND a.visibility IN('archive','timeline')`
		if !force {
			query += ` AND js."duplicatesDetectedAt" IS NULL`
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

// WorkerDuplicateAsset 在 ctx 下读取原单资产及可空向量，资产缺失返回 nil，SQL/解码错误传播。
func (s *WorkerDuplicateStore) WorkerDuplicateAsset(ctx context.Context, id string) (*ports.WorkerDuplicateAsset, error) {
	raw, err := s.queries.WorkerDuplicateAsset(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var asset ports.WorkerDuplicateAsset
	if err := json.Unmarshal(raw, &asset); err != nil {
		return nil, err
	}
	return &asset, nil
}

// SearchWorkerDuplicates 在 ctx 下使用原独立事务及当前 CLIP probes，候选排序和余弦距离完全由 vector 执行。
// 事务只包查询，不把后续 merge/检测时间纳入；取消后仍用独立清理 context 回滚并释放连接。
func (s *WorkerDuplicateStore) SearchWorkerDuplicates(ctx context.Context, asset ports.WorkerDuplicateAsset, maxDistance float64) ([]ports.WorkerDuplicateCandidate, error) {
	probes := s.clipProbes()
	if probes < 1 {
		return nil, errors.New("invalid duplicate vector index probes")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if _, err := tx.Exec(ctx, "SET LOCAL vchordrq.probes = "+strconv.Itoa(probes)); err != nil {
		return nil, workerStoreFailure(err)
	}
	rows, err := sqlcgen.New(tx).SearchWorkerDuplicates(ctx, sqlcgen.SearchWorkerDuplicatesParams{Embedding: *asset.Embedding, OwnerID: asset.OwnerID, AssetID: asset.ID, AssetType: asset.Type, MaxDistance: maxDistance})
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, workerStoreFailure(err)
	}
	result := make([]ports.WorkerDuplicateCandidate, len(rows))
	for i, row := range rows {
		result[i] = ports.WorkerDuplicateCandidate{AssetID: row.AssetID, DuplicateID: row.DuplicateId}
	}
	return result, nil
}

// MergeWorkerDuplicates 在 ctx 下沿原无 owner/status 额外过滤的一条 UPDATE 合并 target/ids/sourceGroups。
func (s *WorkerDuplicateStore) MergeWorkerDuplicates(ctx context.Context, target string, ids, sourceGroups []string) error {
	return workerStoreFailure(s.queries.MergeWorkerDuplicates(ctx, sqlcgen.MergeWorkerDuplicatesParams{Target: target, AssetIds: ids, SourceGroups: sourceGroups}))
}

// ClearWorkerDuplicate 在 ctx 下清空 id 的原组引用，不清理其他单成员组。
func (s *WorkerDuplicateStore) ClearWorkerDuplicate(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.ClearWorkerDuplicate(ctx, id))
}

// MarkWorkerDuplicatesDetected 在 ctx 下独立 upsert ids/now，只更新 duplicatesDetectedAt，保留其他阶段时间。
func (s *WorkerDuplicateStore) MarkWorkerDuplicatesDetected(ctx context.Context, ids []string, now time.Time) error {
	return workerStoreFailure(s.queries.MarkWorkerDuplicatesDetected(ctx, sqlcgen.MarkWorkerDuplicatesDetectedParams{Ids: ids, Now: now}))
}

// QueueWorkerDuplicateTasks 在 ctx 下保留 attempts 并提交 ids 的原阶段账本，空批不执行 SQL。
func (s *WorkerDuplicateStore) QueueWorkerDuplicateTasks(ctx context.Context, ids []string, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	return workerStoreFailure(s.queries.QueueWorkerDuplicateTasks(ctx, sqlcgen.QueueWorkerDuplicateTasksParams{Ids: ids, Now: now}))
}

// FailWorkerDuplicateTask 在 ctx 下独立标记单个 id 的派发失败；调用方尽力逐个处理，不能把单行失败回滚成整批失败。
func (s *WorkerDuplicateStore) FailWorkerDuplicateTask(ctx context.Context, id string, cause error) error {
	return s.FailWorkerTask(ctx, domain.WorkerTaskRef{AssetID: id, Stage: "duplicate-detection"}, cause, false)
}
