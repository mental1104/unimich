package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"iter"
	"log/slog"
	"math"
	"strconv"
	"sync"
	"time"
)

// WorkerFacialRecognitionStore 借用共享池/probes并持有进程900串行门，保持锁与业务查询独立连接。
type WorkerFacialRecognitionStore struct {
	*IdentityStore
	gate            chan struct{}
	probes          func() int
	vectorExtension string
}

// NewWorkerFacialRecognitionStore 至少借用两连接池，extension限原vector/vchord，probes实时读取角色索引状态。
func NewWorkerFacialRecognitionStore(pool *pgxpool.Pool, extension string, probes func() int) (*WorkerFacialRecognitionStore, error) {
	if pool == nil || pool.Config().MaxConns < 2 || probes == nil || (extension != "vector" && extension != "vchord") {
		return nil, errors.New("invalid facial recognition store dependencies")
	}
	return &WorkerFacialRecognitionStore{NewIdentityStore(pool), make(chan struct{}, 1), probes, extension}, nil
}

// WithWorkerFacialRecognitionLock 在ctx下取得原900锁；任何锁状态不确定的连接Hijack同步关闭，不放回池。
// 解锁采用独立五秒清理context，错误按原finally覆盖主体错误，退出前释放进程门。
func (s *WorkerFacialRecognitionStore) WithWorkerFacialRecognitionLock(ctx context.Context, callback func() error) (err error) {
	if err = ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.gate <- struct{}{}:
	}
	defer func() { <-s.gate }()
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	queries := sqlcgen.New(conn)
	if err = queries.LockWorkerFacialRecognition(ctx); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Hijack().Close(cleanup)
		return workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if unlockErr := queries.UnlockWorkerFacialRecognition(cleanup); unlockErr != nil {
			_ = conn.Hijack().Close(cleanup)
			err = workerStoreFailure(unlockErr)
		}
	}()
	return callback()
}

// WorkerRecognitionFace 在ctx下读取原脸及asset/user关系，缺少face返回nil，关联NULL保留给原failed判断。
func (s *WorkerFacialRecognitionStore) WorkerRecognitionFace(ctx context.Context, id string) (*ports.WorkerRecognitionFace, error) {
	raw, err := s.queries.WorkerRecognitionFace(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var face ports.WorkerRecognitionFace
	if err = json.Unmarshal(raw, &face); err != nil {
		return nil, err
	}
	return &face, nil
}

// WorkerRecognitionFaces 按force/cluster保留原getAllFaces范围，无额外asset删除或visible过滤，提前停止释放行。
func (s *WorkerFacialRecognitionStore) WorkerRecognitionFaces(ctx context.Context, force bool, cluster string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		query := `SELECT f.id FROM asset_face f`
		args := []any{}
		if cluster != "" {
			query += ` JOIN asset a ON a.id=f."assetId" JOIN "user" u ON u.id=a."ownerId"`
		}
		query += ` WHERE f."deletedAt" IS NULL AND f."isVisible" IS TRUE`
		if !force {
			query += ` AND f."personGroupId" IS NULL`
		}
		if !force || cluster != "" {
			query += ` AND f."sourceType"='machine-learning'`
		}
		if cluster != "" {
			query += ` AND u."clusterGroupId"=$1::uuid`
			args = append(args, cluster)
		}
		rows, err := s.pool.Query(ctx, query, args...)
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

// WorkerRecognitionLastRun 保留原可空lastRun字符串，不做时间格式转换。
func (s *WorkerFacialRecognitionStore) WorkerRecognitionLastRun(ctx context.Context) (*string, error) {
	raw, err := s.ServerMetadata(ctx, "facial-recognition-state")
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var state struct{ LastRun *string }
	if err = json.Unmarshal(raw, &state); err != nil {
		return nil, err
	}
	return state.LastRun, nil
}

// WorkerRecognitionLatestFaceDate 返回原MAX::text格式，保留原nightly的字符串比较语义。
func (s *WorkerFacialRecognitionStore) WorkerRecognitionLatestFaceDate(ctx context.Context) (*string, error) {
	value, err := s.queries.WorkerRecognitionLatestFaceDate(ctx)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	if value == "" {
		return nil, nil
	}
	date, ok := value.(string)
	if !ok {
		return nil, errors.New("invalid facial recognition latest date projection")
	}
	return &date, nil
}

// SetWorkerRecognitionLastRun 在全部入队完成后独立提交lastRun，失败不撤回已有任务。
func (s *WorkerFacialRecognitionStore) SetWorkerRecognitionLastRun(ctx context.Context, lastRun string) error {
	return workerStoreFailure(s.queries.SetWorkerRecognitionLastRun(ctx, lastRun))
}

// UnassignWorkerRecognitionFaces 按原可选cluster清除ML归属，不删除脸/向量。
func (s *WorkerFacialRecognitionStore) UnassignWorkerRecognitionFaces(ctx context.Context, cluster string) error {
	return workerStoreFailure(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := sqlcgen.New(tx).UnassignWorkerRecognitionFaces(ctx, cluster); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM fork_asset_task_status t USING asset a
 WHERE t."assetId"=a.id AND t."taskName" LIKE 'facial-recognition:%'
 AND ($1::text='' OR a."ownerId" IN (SELECT id FROM "user" WHERE "clusterGroupId"=NULLIF($1::text,'')::uuid))`, cluster)
		return err
	}))
}

// VacuumWorkerFacialRecognition 并行维护原asset_face/person；VACUUM只警告，REINDEX失败传播并等在途操作退出。
func (s *WorkerFacialRecognitionStore) VacuumWorkerFacialRecognition(ctx context.Context) error {
	var pending sync.WaitGroup
	failures := make(chan error, 2)
	for _, table := range []string{"asset_face", "person"} {
		pending.Add(1)
		go func() {
			defer pending.Done()
			if _, err := s.pool.Exec(ctx, "VACUUM ANALYZE "+table); err != nil {
				slog.Warn("Failed to vacuum table", "table", table, "error", err)
			}
			if _, err := s.pool.Exec(ctx, "REINDEX TABLE CONCURRENTLY "+table); err != nil {
				failures <- workerStoreFailure(err)
			}
		}()
	}
	pending.Wait()
	close(failures)
	for err := range failures {
		return err
	}
	return nil
}

// PrewarmWorkerRecognitionFaces 仅对原vchord扩展执行face_index真实prewarm，vector保持空操作。
func (s *WorkerFacialRecognitionStore) PrewarmWorkerRecognitionFaces(ctx context.Context) error {
	if s.vectorExtension != "vchord" {
		return ctx.Err()
	}
	_, err := s.pool.Exec(ctx, `SELECT vchordrq_prewarm('face_index')`)
	return workerStoreFailure(err)
}

// SearchWorkerRecognitionFaces 在独立事务内设置实时face probes；取消后独立回滚，不把人物创建纳入事务。
func (s *WorkerFacialRecognitionStore) SearchWorkerRecognitionFaces(ctx context.Context, options ports.WorkerRecognitionSearch) ([]ports.WorkerRecognitionMatch, error) {
	if math.IsNaN(options.NumResults) || math.IsInf(options.NumResults, 0) || math.Trunc(options.NumResults) != options.NumResults || options.NumResults < 1 || options.NumResults > 1000 {
		return nil, fmt.Errorf("Invalid value for 'numResults': %v", options.NumResults)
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
	if _, err = tx.Exec(ctx, "SET LOCAL vchordrq.probes = "+strconv.Itoa(s.probes())); err != nil {
		return nil, workerStoreFailure(err)
	}
	rows, err := sqlcgen.New(tx).SearchWorkerRecognitionFaces(ctx, sqlcgen.SearchWorkerRecognitionFacesParams{ClusterGroupID: options.ClusterGroupID, Embedding: options.Embedding, NumResults: int32(options.NumResults), MaxDistance: options.MaxDistance, HasPerson: options.HasPerson, MinBirthDate: options.MinBirthDate})
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, workerStoreFailure(err)
	}
	matches := make([]ports.WorkerRecognitionMatch, len(rows))
	for i, row := range rows {
		matches[i] = ports.WorkerRecognitionMatch{ID: row.ID, PersonGroupID: row.PersonGroupId}
	}
	return matches, nil
}

// CreateWorkerRecognitionGroup 使用原数据库默认ID和当前owner的cluster，不在Go生成替代UUID。
func (s *WorkerFacialRecognitionStore) CreateWorkerRecognitionGroup(ctx context.Context, owner string) (string, error) {
	id, err := s.queries.CreateWorkerRecognitionGroup(ctx, owner)
	return id, workerStoreFailure(err)
}

// WorkerRecognitionPersonExists 只投影原未使用人物对象的存在性，不装配sharing返回字段。
func (s *WorkerFacialRecognitionStore) WorkerRecognitionPersonExists(ctx context.Context, owner, group string) (bool, error) {
	return s.queries.WorkerRecognitionPersonExists(ctx, sqlcgen.WorkerRecognitionPersonExistsParams{OwnerID: owner, PersonGroupID: group})
}

// CreateWorkerRecognitionPerson 独立提交当前owner版本；缩略图失败时仍保留人物，与原业务一致。
func (s *WorkerFacialRecognitionStore) CreateWorkerRecognitionPerson(ctx context.Context, owner, group, face string) error {
	return workerStoreFailure(s.queries.CreateWorkerRecognitionPerson(ctx, sqlcgen.CreateWorkerRecognitionPersonParams{OwnerID: owner, PersonGroupID: group, FaceID: face}))
}

// AssignWorkerRecognitionFace 在缩略图派发成功之后单独UPDATE当前脸，不扩展到邻近脸。
func (s *WorkerFacialRecognitionStore) AssignWorkerRecognitionFace(ctx context.Context, face, group string) error {
	return workerStoreFailure(s.queries.AssignWorkerRecognitionFace(ctx, sqlcgen.AssignWorkerRecognitionFaceParams{FaceID: face, PersonGroupID: group}))
}

// 900 锁内以资产和人脸双键覆盖最近一次执行结果，删除的脸和非 ML 来源不建账。
// 使用数据库时间，避免把错误原文、人脸向量或人物标识写入账本。
const recordRecognitionSQL = `INSERT INTO fork_asset_task_status
 ("assetId","taskName",status,attempts,"queuedAt","completedAt","failedAt")
 SELECT "assetId",'facial-recognition:' || id::text,$2::text,1,
 CASE WHEN $2='queued' THEN now() END,CASE WHEN $2='completed' THEN now() END,CASE WHEN $2='failed' THEN now() END
 FROM asset_face WHERE id=$1 AND "deletedAt" IS NULL AND "sourceType"='machine-learning'
 ON CONFLICT ("assetId","taskName") DO UPDATE SET status=excluded.status,
 attempts=fork_asset_task_status.attempts+1,"updatedAt"=now(),
 "queuedAt"=excluded."queuedAt","completedAt"=excluded."completedAt","failedAt"=excluded."failedAt"`

func (s *WorkerFacialRecognitionStore) RecordWorkerRecognition(ctx context.Context, id, status string) error {
	_, err := s.pool.Exec(ctx, recordRecognitionSQL, id, status)
	return workerStoreFailure(err)
}
