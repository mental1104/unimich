package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"strings"
	"time"
	"unicode"
)

// WorkerStorageBootstrapStore 借用pool，不缓存锁状态或提前读写system metadata。
type WorkerStorageBootstrapStore struct{ pool *pgxpool.Pool }

// workerStorageBootstrapSession 将挂载/根迁移查询绑定当前真正持锁连接。
type workerStorageBootstrapSession struct {
	connection *pgxpool.Conn
	q          *sqlcgen.Queries
}

// NewWorkerStorageBootstrapStore 构造可直接装配的启动存储，不自行调用Bootstrap或迁移。
func NewWorkerStorageBootstrapStore(pool *pgxpool.Pool) *WorkerStorageBootstrapStore {
	return &WorkerStorageBootstrapStore{pool}
}

// WithWorkerStorageBootstrapLock 在300/700专属连接持有原会话锁，取消/解锁异常销毁会话，避免带锁连接回池。
func (s *WorkerStorageBootstrapStore) WithWorkerStorageBootstrapLock(ctx context.Context, key int64, action func(ports.WorkerStorageBootstrapSession) error) (err error) {
	if key != 300 && key != 700 {
		return errors.New("unsupported storage bootstrap lock")
	}
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	if _, err = connection.Exec(ctx, "SELECT pg_advisory_lock($1)", key); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Hijack().Close(cleanup)
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var unlocked bool
		e := connection.QueryRow(cleanup, "SELECT pg_advisory_unlock($1)", key).Scan(&unlocked)
		if e != nil || !unlocked {
			if e == nil {
				e = errors.New("storage bootstrap lock missing")
			}
			err = errors.Join(err, e, connection.Hijack().Close(cleanup))
			return
		}
		connection.Release()
	}()
	return action(&workerStorageBootstrapSession{connection, sqlcgen.New(connection)})
}

// StorageBootstrapMetadata 仅读取当前持锁连接上的原键，缺失返回nil而非伪造默认值。
func (s *workerStorageBootstrapSession) StorageBootstrapMetadata(ctx context.Context, key string) (json.RawMessage, error) {
	value, err := s.q.WorkerStorageBootstrapMetadata(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return json.RawMessage(value), err
}

// SetStorageBootstrapMetadata 替换单个原JSON键，不清理其它字段或扩大事务范围。
func (s *workerStorageBootstrapSession) SetStorageBootstrapMetadata(ctx context.Context, key string, value json.RawMessage) error {
	return s.q.SetWorkerStorageBootstrapMetadata(ctx, sqlcgen.SetWorkerStorageBootstrapMetadataParams{Key: key, Value: []byte(value)})
}

// StorageBootstrapSamples 沿原无排序LIMIT3抽样，只有首条供根判断。
func (s *workerStorageBootstrapSession) StorageBootstrapSamples(ctx context.Context) ([]string, error) {
	return s.q.WorkerStorageBootstrapSamples(ctx)
}

// workerStorageBootstrapRegex 保留原去单个尾斜杠与JS正则特殊字符转义；SQL参数化防止路径引号破坏语句。
func workerStorageBootstrapRegex(source string) string {
	var escaped strings.Builder
	escaped.WriteByte('^')
	for _, r := range strings.TrimSuffix(source, "/") {
		space := r >= 9 && r <= 13 || r == 0x2028 || r == 0x2029 || r == 0xfeff || unicode.Is(unicode.Zs, r)
		if space || strings.ContainsRune("-[]{}()*+?.,\\^$|#", r) {
			escaped.WriteByte('\\')
		}
		escaped.WriteRune(r)
	}
	return escaped.String()
}

// MigrateStorageBootstrapPaths 在同一连接独立事务迁移原四表；不加WHERE，保留原全行触发器/更新游标副作用。
func (s *workerStorageBootstrapSession) MigrateStorageBootstrapPaths(ctx context.Context, source, target string) error {
	tx, err := s.connection.Begin(ctx)
	if err != nil {
		return err
	}
	defer workerReferenceRollback(tx)
	q := s.q.WithTx(tx)
	pattern := workerStorageBootstrapRegex(source)
	target = strings.TrimSuffix(target, "/")
	if err = q.MigrateWorkerStorageBootstrapAssets(ctx, sqlcgen.MigrateWorkerStorageBootstrapAssetsParams{SourceRegex: pattern, Target: target}); err != nil {
		return err
	}
	if err = q.MigrateWorkerStorageBootstrapFiles(ctx, sqlcgen.MigrateWorkerStorageBootstrapFilesParams{SourceRegex: pattern, Target: target}); err != nil {
		return err
	}
	if err = q.MigrateWorkerStorageBootstrapPeople(ctx, sqlcgen.MigrateWorkerStorageBootstrapPeopleParams{SourceRegex: pattern, Target: target}); err != nil {
		return err
	}
	if err = q.MigrateWorkerStorageBootstrapUsers(ctx, sqlcgen.MigrateWorkerStorageBootstrapUsersParams{SourceRegex: pattern, Target: target}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
