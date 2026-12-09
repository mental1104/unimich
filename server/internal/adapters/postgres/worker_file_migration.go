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

// WorkerMigrationAssets 在ctx下按原无排序流筛选未删除资产；停止迭代及时释放查询连接。
func (s *IdentityStore) WorkerMigrationAssets(ctx context.Context) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		rows, err := s.pool.Query(ctx, `SELECT id FROM asset WHERE "deletedAt" IS NULL`)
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

// WorkerMigrationPeople 流式读取原全部人物版本，不排除hidden或共享人物组，不在Go内收集整表。
func (s *IdentityStore) WorkerMigrationPeople(ctx context.Context) iter.Seq2[ports.WorkerMigrationPerson, error] {
	return func(yield func(ports.WorkerMigrationPerson, error) bool) {
		rows, err := s.pool.Query(ctx, `SELECT "ownerId","personGroupId","thumbnailPath" FROM person`)
		if err != nil {
			yield(ports.WorkerMigrationPerson{}, workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var person ports.WorkerMigrationPerson
			if err := rows.Scan(&person.OwnerID, &person.PersonGroupID, &person.ThumbnailPath); err != nil {
				yield(person, workerStoreFailure(err))
				return
			}
			if !yield(person, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(ports.WorkerMigrationPerson{}, workerStoreFailure(err))
		}
	}
}

// WorkerMigrationAsset 在ctx下读取id的原快照，缺失返回nil；不限制软删除状态。
func (s *IdentityStore) WorkerMigrationAsset(ctx context.Context, id string) (*ports.WorkerMigrationAsset, error) {
	raw, err := s.queries.WorkerMigrationAsset(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var result ports.WorkerMigrationAsset
	if err = json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// WorkerMigrationPerson 在ctx下精确读取owner/group版本，省略未使用的sharing返回装配。
func (s *IdentityStore) WorkerMigrationPerson(ctx context.Context, owner, group string) (*ports.WorkerMigrationPerson, error) {
	raw, err := s.queries.WorkerMigrationPerson(ctx, sqlcgen.WorkerMigrationPersonParams{OwnerId: owner, PersonGroupId: group})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var result ports.WorkerMigrationPerson
	if err = json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// migrationRecord 将真实jsonb解码为日志；required=true时缺失沿原executeTakeFirstOrThrow报no result。
func migrationRecord(raw []byte, err error, required bool) (*ports.WorkerMigrationRecord, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		if required {
			return nil, errors.New("no result")
		}
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var result ports.WorkerMigrationRecord
	if err = json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// WorkerMigrationRecord 在ctx下取entity/type的首项恢复记录，缺失正常返回nil。
func (s *IdentityStore) WorkerMigrationRecord(ctx context.Context, entity, kind string) (*ports.WorkerMigrationRecord, error) {
	raw, err := s.queries.WorkerMigrationRecord(ctx, sqlcgen.WorkerMigrationRecordParams{EntityId: entity, PathType: kind})
	return migrationRecord(raw, err, false)
}

// CreateWorkerMigrationRecord 独立提交本轮日志，返回数据库生成ID；ctx取消停止插入。
func (s *IdentityStore) CreateWorkerMigrationRecord(ctx context.Context, entity, kind, old, next string) (ports.WorkerMigrationRecord, error) {
	raw, err := s.queries.CreateWorkerMigrationRecord(ctx, sqlcgen.CreateWorkerMigrationRecordParams{EntityId: entity, PathType: kind, OldPath: old, NewPath: next})
	result, err := migrationRecord(raw, err, true)
	if err != nil {
		return ports.WorkerMigrationRecord{}, err
	}
	return *result, nil
}

// UpdateWorkerMigrationRecord 独立提交id日志的恢复位置和新目标，缺失不能被视作成功。
func (s *IdentityStore) UpdateWorkerMigrationRecord(ctx context.Context, id, old, next string) (ports.WorkerMigrationRecord, error) {
	raw, err := s.queries.UpdateWorkerMigrationRecord(ctx, sqlcgen.UpdateWorkerMigrationRecordParams{ID: id, OldPath: old, NewPath: next})
	result, err := migrationRecord(raw, err, true)
	if err != nil {
		return ports.WorkerMigrationRecord{}, err
	}
	return *result, nil
}

// DeleteWorkerMigrationRecord 在ctx下删除已经保存路径的日志，保留原必需返回一行语义。
func (s *IdentityStore) DeleteWorkerMigrationRecord(ctx context.Context, id string) error {
	_, err := s.queries.DeleteWorkerMigrationRecord(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("no result")
	}
	return workerStoreFailure(err)
}

// SaveWorkerMigrationAssetPath 沿原未编辑upsert，仅更新path；ctx取消或SQL错误不删除恢复日志。
func (s *IdentityStore) SaveWorkerMigrationAssetPath(ctx context.Context, id, kind, path string) error {
	return workerStoreFailure(s.queries.SaveWorkerMigrationAssetPath(ctx, sqlcgen.SaveWorkerMigrationAssetPathParams{AssetId: id, Type: kind, Path: path}))
}

// SaveWorkerMigrationPersonPath 保存owner/group的缩略图，未匹配行沿原no result报错。
func (s *IdentityStore) SaveWorkerMigrationPersonPath(ctx context.Context, owner, group, path string) error {
	_, err := s.queries.SaveWorkerMigrationPersonPath(ctx, sqlcgen.SaveWorkerMigrationPersonPathParams{OwnerId: owner, PersonGroupId: group, ThumbnailPath: path})
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("no result")
	}
	return workerStoreFailure(err)
}
