// Package futostate 负责原 FUTO PostgreSQL schema 和安装身份初始化，不依赖 Node 或另一个 API 进程。
package futostate

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrationNames 是原文件提供器的排序结果；不将未知版本账本静默标记为已兼容。
var migrationNames = []string{"1793295581871-InitialMigration", "1794492929949-InstallationId", "1794502867591-MarkDefaultSchedules", "1794844179560-RepositoryName"}

// State 拥有原模块 advisory lock 所在的独占连接；Close 必须先于连接池关闭调用。
// 负责schema、旧SQLite导入与安装身份，不代替调度器/Restic的后续ready检查。
type State struct {
	pool      *pgxpool.Pool
	path      string
	cachePath string
	lock      *pgxpool.Conn
	// lifecycle 串行化锁会话查询、初始化、主动恢复与关闭，pgx 专用连接不并发使用。
	lifecycle sync.Mutex
	closed    bool
}

// New 注入本代 pool、原 state path 与当前 cachePath；初始化时只清除已废弃的原目录内缓存。
func New(pool *pgxpool.Pool, statePath, cachePath string) *State {
	return &State{pool: pool, path: statePath, cachePath: cachePath}
}

// cleanupContext 限制后台连接清理时间，不复用已经取消的请求/服务上下文。
func cleanupContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// Initialize 在 ctx 下获得原模块锁、执行原迁移并保留或创建安装身份。
// 返回错误仅代表 FUTO 初始化失败；装配层保持主 API 可用，不生成替代已有备份的密钥。
func (s *State) Initialize(ctx context.Context) error {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.closed {
		return errors.New("backup state is closed")
	}
	return s.initialize(ctx)
}

// TruncateDevelopment 仅供已通过开发环境门禁的显式重置：清空原前缀表，保留原迁移账本，不删除媒体/远端快照。
// ctx 取消会中止数据库操作；所有表在同一 TRUNCATE 语句中清空，标识符由驱动引用，不接受客户端输入。
func (s *State) TruncateDevelopment(ctx context.Context) error {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.closed {
		return errors.New("backup state is closed")
	}
	rows, e := s.pool.Query(ctx, "SELECT tablename FROM pg_tables WHERE schemaname=current_schema() AND starts_with(tablename,'futo_backups_') AND tablename NOT IN('futo_backups_kysely_migrations','futo_backups_kysely_migrations_lock')")
	if e != nil {
		return errors.New("backup development table discovery failed")
	}
	var names []string
	for rows.Next() {
		var name string
		if e = rows.Scan(&name); e != nil {
			rows.Close()
			return e
		}
		names = append(names, pgx.Identifier{name}.Sanitize())
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	if len(names) == 0 {
		return nil
	}
	_, e = s.pool.Exec(ctx, "TRUNCATE "+strings.Join(names, ","))
	return e
}

// initialize 在调用者持有 lifecycle 时重建原 schema/身份；已有模块锁不重复 acquire，避免重入计数和连接泄漏。
func (s *State) initialize(ctx context.Context) error {
	held := s.moduleLockHeld(ctx)
	if !held {
		s.releaseModuleLock()
		connection, e := s.pool.Acquire(ctx)
		if e != nil {
			return errors.New("backup module lock connection failed")
		}
		var acquired bool
		if e = connection.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtext('futo_backups_module_config'))").Scan(&acquired); e != nil {
			connection.Release()
			return errors.New("backup module lock failed")
		}
		if acquired {
			s.lock = connection
		} else {
			connection.Release()
		}
	}
	if s.lock != nil {
		s.discardPreviousCache()
	}
	if e := s.migrate(ctx); e != nil {
		return e
	}
	if e := s.legacyBoundary(ctx); e != nil {
		return e
	}
	return s.initializeIdentity(ctx)
}

// discardPreviousCache 仅移除旧 state/restic-cache；等于当前缓存时保留，删除失败按原语义警告但不阻断初始化。
// Stat 与原 existsSync 一样不把悬空链接当作存在；RemoveAll 不跟随目录符号链接。
func (s *State) discardPreviousCache() {
	previous, e := filepath.Abs(filepath.Join(s.path, "restic-cache"))
	if e != nil {
		return
	}
	if s.cachePath != "" {
		current, e := filepath.Abs(s.cachePath)
		if e == nil && current == previous {
			return
		}
	}
	if _, e := os.Stat(previous); e != nil {
		return
	}
	if e := os.RemoveAll(previous); e != nil {
		slog.Warn("Previous backup cache cleanup failed")
	}
}

// moduleLockHeld 在 lifecycle 内查询本专用会话实际持有的原锁；驱动句柄未关闭不代表服务器仍持锁。
// ctx 为本次有界数据库检查；网络错误或锁已被释放均返回 false，不在旧任务仍存活时重新竞争锁。
func (s *State) moduleLockHeld(ctx context.Context) bool {
	if s.closed || s.lock == nil || s.lock.Conn().PgConn().IsClosed() {
		return false
	}
	var held bool
	e := s.lock.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype='advisory' AND pid=pg_backend_pid() AND objsubid=1 AND classid=((hashtext('futo_backups_module_config')::bigint>>32)&4294967295)::oid AND objid=(hashtext('futo_backups_module_config')::bigint&4294967295)::oid)").Scan(&held)
	return e == nil && held
}

// HasLock 在领取任务/触发计划前核验真实会话；最多等待一秒数据库响应，断线按无锁处理。
// lifecycle 与主动恢复互斥，恢复未完成时不会凭旧句柄领取任务。
func (s *State) HasLock() bool {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return s.moduleLockHeld(ctx)
}

// Monitor 每秒核验曾获得的模块锁，意外失锁只通知 onLost 一次，交给服务监督器关闭旧任务再重建。
// parent 为服务生命周期；返回函数取消并等待观察线程，应先于 Close 调用。未获得锁的备用实例不触发重启。
func (s *State) Monitor(parent context.Context, onLost func()) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			s.lifecycle.Lock()
			check, stop := context.WithTimeout(ctx, time.Second)
			lost := !s.closed && s.lock != nil && !s.moduleLockHeld(check)
			stop()
			s.lifecycle.Unlock()
			if lost && ctx.Err() == nil {
				slog.Warn("Backup module lock lost; rebuilding service generation")
				onLost()
				return
			}
		}
	}()
	return func() { cancel(); <-done }
}

// WithDatabaseRestore 仅包装现有已授权恢复 operation：先释放本模块锁，与监视器互斥执行原恢复，再重建模块身份。
// ctx 控制恢复和初始化；成功/失败均清理旧池连接，不把主动终止 PG 会话当意外断线，不改写原恢复错误。
func (s *State) WithDatabaseRestore(ctx context.Context, operation func() error) error {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.closed {
		return errors.New("backup state is closed")
	}
	s.releaseModuleLock()
	restoreError := operation()
	s.pool.Reset()
	initializeError := s.initialize(ctx)
	return errors.Join(restoreError, initializeError)
}

// Reinitialize 在 ctx 下释放旧模块会话、重置恢复后失效的池连接，再重新执行原迁移和身份初始化。
// 只供真实数据库恢复后的同代重建调用；不负责计划/任务/集成 bootstrap，不将这一步当作 ready。
func (s *State) Reinitialize(ctx context.Context) error {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.closed {
		return errors.New("backup state is closed")
	}
	s.releaseModuleLock()
	s.pool.Reset()
	return s.initialize(ctx)
}

// releaseModuleLock 在持有 lifecycle 时先撤下对外锁状态，再有限释放旧会话；死连接必须从池中移除。
func (s *State) releaseModuleLock() {
	connection := s.lock
	s.lock = nil
	if connection == nil {
		return
	}
	ctx, cancel := cleanupContext()
	defer cancel()
	var released bool
	e := connection.QueryRow(ctx, "SELECT pg_advisory_unlock(hashtext('futo_backups_module_config'))").Scan(&released)
	if e != nil || !released {
		_ = connection.Hijack().Close(ctx)
	} else {
		connection.Release()
	}
}

// Close 幂等关闭本代状态并释放当前模块锁；恢复重建后的新会话也必须回收，关闭后不能再次初始化。
func (s *State) Close() {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	s.releaseModuleLock()
}

// migrate 使用原 Kysely PostgreSQL advisory lock 和原账本，不重写已执行迁移。
// 所有 pending up SQL 与账本在同一事务内提交；未知条目/缺口先拒绝，不能制造迁移成功记录。
func (s *State) migrate(ctx context.Context) error {
	connection, e := s.pool.Acquire(ctx)
	if e != nil {
		return errors.New("backup migration connection failed")
	}
	// 原 PostgresAdapter 的锁 ID/超时；使用独占会话并在任何错误路径显式释放。
	_, e = connection.Exec(ctx, "WITH set_timeout AS (SELECT set_config('lock_timeout','3600000',true)) SELECT pg_advisory_lock(3853314791062309107) FROM set_timeout")
	if e != nil {
		_ = connection.Hijack().Close(context.Background())
		return errors.New("backup migration lock failed")
	}
	defer func() {
		cleanup, cancel := cleanupContext()
		defer cancel()
		var released bool
		e := connection.QueryRow(cleanup, "SELECT pg_advisory_unlock(3853314791062309107)").Scan(&released)
		if e != nil || !released {
			_ = connection.Hijack().Close(cleanup)
		} else {
			connection.Release()
		}
	}()
	tx, e := connection.Begin(ctx)
	if e != nil {
		return errors.New("backup migration transaction failed")
	}
	defer func() { cleanup, cancel := cleanupContext(); defer cancel(); _ = tx.Rollback(cleanup) }()
	_, e = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS futo_backups_kysely_migrations(name varchar(255) PRIMARY KEY,timestamp varchar(255) NOT NULL);
CREATE TABLE IF NOT EXISTS futo_backups_kysely_migrations_lock(id varchar(255) PRIMARY KEY,is_locked integer DEFAULT 0 NOT NULL);
INSERT INTO futo_backups_kysely_migrations_lock(id,is_locked)VALUES('migration_lock',0)ON CONFLICT(id)DO NOTHING;`)
	if e != nil {
		return errors.New("backup migration ledger unavailable")
	}
	rows, e := tx.Query(ctx, "SELECT name FROM futo_backups_kysely_migrations ORDER BY name")
	if e != nil {
		return errors.New("backup migration ledger read failed")
	}
	executed := []string{}
	for rows.Next() {
		var name string
		if e = rows.Scan(&name); e != nil {
			rows.Close()
			return errors.New("backup migration ledger decode failed")
		}
		executed = append(executed, name)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return errors.New("backup migration ledger read failed")
	}
	if e = validateLedger(executed); e != nil {
		return e
	}
	for _, name := range migrationNames[len(executed):] {
		statement, e := migrationFiles.ReadFile("migrations/" + name + ".sql")
		if e != nil {
			return errors.New("backup migration resource missing")
		}
		if _, e = tx.Exec(ctx, string(statement)); e != nil {
			return fmt.Errorf("backup migration %s failed", name)
		}
		if _, e = tx.Exec(ctx, "INSERT INTO futo_backups_kysely_migrations(name,timestamp)VALUES($1,$2)", name, time.Now().UTC().Format("2006-01-02T15:04:05.000Z")); e != nil {
			return errors.New("backup migration ledger write failed")
		}
	}
	if e = tx.Commit(ctx); e != nil {
		return errors.New("backup migration commit failed")
	}
	return nil
}

// validateLedger 检查 executed 是冻结原迁移的连续前缀；返回错误不含私人数据。
func validateLedger(executed []string) error {
	if len(executed) > len(migrationNames) {
		return errors.New("unsupported backup migration ledger")
	}
	for i, name := range executed {
		if name != migrationNames[i] {
			return errors.New("unsupported backup migration ledger")
		}
	}
	return nil
}

// legacyBoundary 在ctx下按原顺序导入当前state.sqlite3，再归档为.imported；已有PG配置不重复读取旧数据。
// 目标存在则保留两者并报错，导入/关闭/提交失败均保留原文件，不建立替代已有备份的新身份。
func (s *State) legacyBoundary(ctx context.Context) error {
	path := filepath.Join(s.path, "state.sqlite3")
	if _, e := os.Stat(path); errors.Is(e, os.ErrNotExist) {
		return nil
	} else if e != nil {
		return errors.New("legacy backup state unavailable")
	}
	var existing bool
	if e := s.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM futo_backups_config)").Scan(&existing); e != nil {
		return errors.New("legacy backup import check failed")
	}
	if _, e := os.Lstat(path + ".imported"); !errors.Is(e, os.ErrNotExist) {
		return errors.New("legacy backup import archive already exists or is inaccessible")
	}
	if !existing {
		if e := s.importLegacySQLite(ctx, path); e != nil {
			return e
		}
	}
	if e := os.Rename(path, path+".imported"); e != nil {
		return errors.New("legacy backup import archive failed")
	}
	return nil
}

// initializeIdentity 串行初始化原安装键；已有后端/仓库缺主密钥时拒绝生成不可解密的新身份。
// 新安装的三项随机身份和路径原子保存，所有已存在 JSON 原样保留；不读取/打印密钥内容。
func (s *State) initializeIdentity(ctx context.Context) error {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return errors.New("backup identity transaction failed")
	}
	defer func() { cleanup, cancel := cleanupContext(); defer cancel(); _ = tx.Rollback(cleanup) }()
	if _, e = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('futo_backups_identity_bootstrap'))"); e != nil {
		return errors.New("backup identity lock failed")
	}
	var hasKey bool
	if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM futo_backups_config WHERE key='encryption-key')").Scan(&hasKey); e != nil {
		return errors.New("backup identity read failed")
	}
	if !hasKey {
		var populated bool
		if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM futo_backups_backends) OR EXISTS(SELECT 1 FROM futo_backups_repositories)").Scan(&populated); e != nil {
			return errors.New("backup state summary unavailable")
		}
		if populated {
			return errors.New("backup state contains backends or repositories but no master encryption key; restore original state")
		}
		if e = insertRandomKey(ctx, tx, "encryption-key", "key"); e != nil {
			return e
		}
	}
	// 安装 ID 和会话 secret 只在缺失时生成；不同 Go 启动不会更换已有备份身份。
	idBytes := make([]byte, 16)
	if _, e = rand.Read(idBytes); e != nil {
		return errors.New("backup installation randomness unavailable")
	}
	idBytes[6] = (idBytes[6] & 0x0f) | 0x40
	idBytes[8] = (idBytes[8] & 0x3f) | 0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", idBytes[0:4], idBytes[4:6], idBytes[6:8], idBytes[8:10], idBytes[10:16])
	payload, _ := json.Marshal(map[string]string{"id": id})
	if _, e = tx.Exec(ctx, "INSERT INTO futo_backups_config(key,value)VALUES('installation-id',$1)ON CONFLICT(key)DO NOTHING", payload); e != nil {
		return errors.New("backup installation identity write failed")
	}
	var hasSecret bool
	if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM futo_backups_config WHERE key='session-secret')").Scan(&hasSecret); e != nil {
		return errors.New("backup session identity read failed")
	}
	if !hasSecret {
		if e = insertRandomKey(ctx, tx, "session-secret", "secret"); e != nil {
			return e
		}
	}
	absolute, e := filepath.Abs(s.path)
	if e != nil {
		return errors.New("backup state path invalid")
	}
	payload, _ = json.Marshal(map[string]string{"path": absolute})
	// 原 recordStatePath 在路径相同时不写行，保留原 JSON 中未由本版本解释的字段。
	if _, e = tx.Exec(ctx, "INSERT INTO futo_backups_config(key,value)VALUES('state-path',$1)ON CONFLICT(key)DO UPDATE SET value=excluded.value WHERE futo_backups_config.value->>'path' IS DISTINCT FROM excluded.value->>'path'", payload); e != nil {
		return errors.New("backup state path write failed")
	}
	if e = tx.Commit(ctx); e != nil {
		return errors.New("backup identity commit failed")
	}
	return nil
}

// insertRandomKey 在 ctx/tx 下为原 key 生成 32 字节 hex 随机材料，field 指定原 JSON 形状。
// 参数均由调用方的固定原配置键传入；值只通过绑定参数持久化，绝不拼入诊断信息。
func insertRandomKey(ctx context.Context, tx pgx.Tx, key, field string) error {
	material := make([]byte, 32)
	if _, e := rand.Read(material); e != nil {
		return errors.New("backup key randomness unavailable")
	}
	payload, _ := json.Marshal(map[string]string{field: hex.EncodeToString(material)})
	if _, e := tx.Exec(ctx, "INSERT INTO futo_backups_config(key,value)VALUES($1,$2)ON CONFLICT(key)DO NOTHING", key, payload); e != nil {
		return errors.New("backup key write failed")
	}
	return nil
}
