package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerMemoryStore 保存角色内的记忆生成查询与本地门；借用 pool，持锁和业务至少需要两个连接。
// 每个记忆独立提交，批次与进度没有共同事务；不执行 schema 迁移。
type WorkerMemoryStore struct {
	pool      *pgxpool.Pool
	queries   *sqlcgen.Queries
	localGate chan struct{}
}

var _ ports.WorkerMemoryGenerationStore = (*WorkerMemoryStore)(nil)

// NewWorkerMemoryStore 返回角色共用实例；pool 生命周期归装配层，不连接或启动后台任务。
func NewWorkerMemoryStore(pool *pgxpool.Pool) *WorkerMemoryStore {
	return &WorkerMemoryStore{pool, sqlcgen.New(pool), make(chan struct{}, 1)}
}

// WithWorkerMemoryGenerationLock 在 ctx 下取得本地门与 777 会话锁后调用 callback。
// 解锁使用独立 5 秒期限，失败关闭物理连接；原 finally 的解锁错误覆盖业务错误。
func (s *WorkerMemoryStore) WithWorkerMemoryGenerationLock(ctx context.Context, callback func() error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.localGate <- struct{}{}:
	}
	defer func() { <-s.localGate }()
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer connection.Release()
	q := sqlcgen.New(connection)
	if err := q.LockWorkerMemoryGeneration(ctx); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Hijack().Close(cleanup)
		return workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if releaseErr := q.UnlockWorkerMemoryGeneration(cleanup); releaseErr != nil {
			_ = connection.Hijack().Close(cleanup)
			err = workerStoreFailure(releaseErr)
		}
	}()
	return callback()
}

// WorkerMemoryOwners 在 ctx 下读取未软删用户和 metadata，返回原创建时间倒序的 ID 快照。
func (s *WorkerMemoryStore) WorkerMemoryOwners(ctx context.Context) ([]string, error) {
	rows, err := s.queries.WorkerMemoryOwners(ctx)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids, nil
}

// ReadWorkerMemoryState 读取 ctx 下原 memories-state；缺失返回 nil，错误不转成空状态。
func (s *WorkerMemoryStore) ReadWorkerMemoryState(ctx context.Context) (json.RawMessage, error) {
	raw, err := s.queries.ServerMetadata(ctx, "memories-state")
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return raw, workerStoreFailure(err)
}

// SaveWorkerMemoryState 独立提交 state 覆盖值，不修改其他元数据；失败不会回滚已创建记忆。
func (s *WorkerMemoryStore) SaveWorkerMemoryState(ctx context.Context, state json.RawMessage) error {
	return workerStoreFailure(s.queries.SaveWorkerMemoryState(ctx, state))
}

// WorkerOnThisDayAssets 在 ctx 下为 ownerID/target 查询往年同日，每年最多 20 张；保留原 SQL 错误。
func (s *WorkerMemoryStore) WorkerOnThisDayAssets(ctx context.Context, ownerID string, target time.Time) ([]ports.WorkerMemoryYear, error) {
	rows, err := s.queries.WorkerOnThisDayAssets(ctx, sqlcgen.WorkerOnThisDayAssetsParams{OwnerID: ownerID, TargetYear: int32(target.Year()), Month: int32(target.Month()), Day: int32(target.Day())})
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	result := make([]ports.WorkerMemoryYear, len(rows))
	for i, row := range rows {
		var assets []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(row.Assets, &assets); err != nil {
			return nil, err
		}
		ids := make([]string, len(assets))
		for i, a := range assets {
			ids[i] = a.ID
		}
		result[i] = ports.WorkerMemoryYear{Year: int(row.Year), AssetIDs: ids}
	}
	return result, nil
}

// WorkerBirthdayPeople 在 ctx 下读取 ownerID/target 的可展示生日人物，非闰年 2/28 包含闰日出生者。
func (s *WorkerMemoryStore) WorkerBirthdayPeople(ctx context.Context, ownerID string, target time.Time) ([]ports.WorkerMemoryBirthday, error) {
	leap := time.Date(target.Year(), 3, 0, 0, 0, 0, 0, time.UTC).Day() == 29
	rows, err := s.queries.WorkerBirthdayPeople(ctx, sqlcgen.WorkerBirthdayPeopleParams{OwnerID: ownerID, TargetYear: int32(target.Year()), Month: int32(target.Month()), Day: int32(target.Day()), LeapObserved: target.Month() == 2 && target.Day() == 28 && !leap})
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	result := make([]ports.WorkerMemoryBirthday, len(rows))
	for i, row := range rows {
		result[i] = ports.WorkerMemoryBirthday{GroupID: row.PersonGroupId, Name: row.Name, BirthDate: time.Date(int(row.Year), time.Month(row.Month), int(row.Day), 0, 0, 0, 0, time.UTC)}
	}
	return result, nil
}

// WorkerBirthdayYears 在 ctx 下查询 ownerID/groupID 从 birthDate 到 until 前的历史生日年份，倒序去重。
func (s *WorkerMemoryStore) WorkerBirthdayYears(ctx context.Context, ownerID, groupID string, birthDate, until time.Time) ([]int, error) {
	rows, err := s.queries.WorkerBirthdayYears(ctx, sqlcgen.WorkerBirthdayYearsParams{OwnerID: ownerID, GroupID: groupID, BirthYear: int32(birthDate.Year()), BirthMonth: int32(birthDate.Month()), BirthDay: int32(birthDate.Day()), UntilDate: pgtype.Date{Time: until, Valid: true}})
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	result := make([]int, len(rows))
	for i, year := range rows {
		result[i] = int(year)
	}
	return result, nil
}

// WorkerBirthdayAssets 在 ctx 下选取 ownerID/groupID 的 date 生日照片，时间倒序、上限 limit；不要求任务状态行。
func (s *WorkerMemoryStore) WorkerBirthdayAssets(ctx context.Context, ownerID, groupID string, date time.Time, limit int) ([]string, error) {
	ids, err := s.queries.WorkerBirthdayAssets(ctx, sqlcgen.WorkerBirthdayAssetsParams{OwnerID: ownerID, GroupID: groupID, Date: pgtype.Date{Time: date, Valid: true}, AssetLimit: int32(limit)})
	return ids, workerStoreFailure(err)
}

// CreateWorkerMemory 在 ctx 下事务创建 ownerID/input 与去重后的成员，提交后执行原详情读取。
// 后置读取失败仍保留已提交记忆；不对批次内其他记忆进行补偿删除。
func (s *WorkerMemoryStore) CreateWorkerMemory(ctx context.Context, ownerID string, input domain.MemoryCreate) error {
	if input.ShowAt == nil || input.HideAt == nil {
		return errors.New("worker memory visibility dates required")
	}
	data, err := json.Marshal(input.Data)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	q := s.queries.WithTx(tx)
	id, err := q.InsertWorkerMemory(ctx, sqlcgen.InsertWorkerMemoryParams{OwnerID: ownerID, Kind: input.Type, Data: data, MemoryAt: input.MemoryAt, ShowAt: *input.ShowAt, HideAt: *input.HideAt})
	if err != nil {
		return workerStoreFailure(err)
	}
	if len(input.AssetIDs) > 0 {
		if err := q.AddMemoryAssetIDs(ctx, sqlcgen.AddMemoryAssetIDsParams{MemoryID: id, Ids: input.AssetIDs}); err != nil {
			return workerStoreFailure(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return workerStoreFailure(err)
	}
	_, err = s.queries.ReadCreatedWorkerMemory(ctx, id)
	return workerStoreFailure(err)
}
