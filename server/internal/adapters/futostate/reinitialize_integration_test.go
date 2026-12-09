package futostate

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestNativeReinitializeOwnedPostgres 仅在归属校验工具提供的全新专用数据库中运行。
// 实际终止本测试的三个模块锁会话，核对重建、不重复 acquire、身份不变、取消恢复和最终释放；不使用主测试库或真实图库。
func TestNativeReinitializeOwnedPostgres(t *testing.T) {
	database := os.Getenv("UNIMICH_FUTO_TEST_DATABASE")
	if database == "" {
		t.Skip("Owned PostgreSQL harness required")
	}
	if !strings.HasPrefix(database, "contract_futostate1970_") {
		t.Fatal("Dedicated synthetic database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cfg, e := pgxpool.ParseConfig("")
	if e != nil || cfg.ConnConfig.Database != database {
		t.Fatal("Invalid owned PostgreSQL configuration")
	}
	cfg.MaxConns = 8
	pool, e := pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		t.Fatal("Owned pool creation failed")
	}
	defer pool.Close()
	observer, e := pgxpool.NewWithConfig(ctx, cfg.Copy())
	if e != nil {
		t.Fatal("Owned observer creation failed")
	}
	defer observer.Close()
	var tables int
	if e = observer.QueryRow(ctx, "SELECT count(*) FROM pg_tables WHERE schemaname='public'").Scan(&tables); e != nil || tables != 0 {
		t.Fatal("Empty dedicated database required")
	}
	path := t.TempDir()
	previous := filepath.Join(path, "restic-cache")
	if e = os.Mkdir(previous, 0700); e != nil {
		t.Fatal(e)
	}
	state := New(pool, path, "")
	defer state.Close()
	if e = state.Initialize(ctx); e != nil || !state.HasLock() {
		t.Fatal("Initial module initialization failed")
	}
	if _, e = os.Stat(previous); !os.IsNotExist(e) {
		t.Fatal("Owner did not discard obsolete cache")
	}
	identity := readTestIdentity(t, ctx, observer)
	if len(identity) != 3 {
		t.Fatal("Original identity keys missing")
	}
	first := ownedModulePID(t, ctx, observer)
	if pool.Stat().AcquiredConns() != 1 {
		t.Fatal("Unexpected initial lease count")
	}
	if e = state.Initialize(ctx); e != nil || ownedModulePID(t, ctx, observer) != first || pool.Stat().AcquiredConns() != 1 {
		t.Fatal("Repeated initialization leaked or replaced module lock")
	}
	t.Log("Initial and repeated initialization preserve one module lease")
	if e = os.Mkdir(previous, 0700); e != nil {
		t.Fatal(e)
	}
	contender := New(pool, path, "")
	if e = contender.Initialize(ctx); e != nil {
		contender.Close()
		t.Fatal("Contender initialization failed")
	}
	if contender.HasLock() {
		contender.Close()
		t.Fatal("Contender acquired existing lock")
	}
	contender.Close()
	if _, e = os.Stat(previous); e != nil {
		t.Fatal("Contender removed owner cache")
	}
	if pool.Stat().AcquiredConns() != 1 {
		t.Fatal("Contender leaked a lease")
	}
	t.Log("Contending state cannot acquire the held module lock")
	// 真实监视器跨过一次有意释放/恢复窗口，不能把主动恢复当作意外失锁。
	lost := make(chan struct{}, 2)
	stopMonitor := state.Monitor(ctx, func() { lost <- struct{}{} })
	defer stopMonitor()
	restoreFailure := errors.New("synthetic owned restore failure")
	if e = state.WithDatabaseRestore(ctx, func() error {
		time.Sleep(1250 * time.Millisecond)
		return restoreFailure
	}); !errors.Is(e, restoreFailure) || !state.HasLock() {
		t.Fatal("Planned restore failed to retain error and rebuild module lock")
	}
	select {
	case <-lost:
		t.Fatal("Planned restore caused an unexpected generation restart")
	default:
	}
	assertTestIdentity(t, identity, readTestIdentity(t, ctx, observer))
	pid := ownedModulePID(t, ctx, observer)
	var terminated bool
	if e = observer.QueryRow(ctx, "SELECT pg_terminate_backend($1) WHERE EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid=$1 AND datname=current_database() AND pid<>pg_backend_pid())", pid).Scan(&terminated); e != nil || !terminated {
		t.Fatal("Owned monitored session termination failed")
	}
	if state.HasLock() {
		t.Fatal("Dead server session was accepted as an active module lock")
	}
	select {
	case <-lost:
	case <-time.After(4 * time.Second):
		t.Fatal("Module lock loss did not notify supervisor")
	}
	stopMonitor()
	select {
	case <-lost:
		t.Fatal("Module lock loss notified more than once")
	default:
	}
	if e = state.Reinitialize(ctx); e != nil || !state.HasLock() {
		t.Fatal("Monitored module recovery failed")
	}
	assertTestIdentity(t, identity, readTestIdentity(t, ctx, observer))
	t.Log("Planned restore preserves original error and identity; unexpected loss fails closed and notifies once")
	for round := 0; round < 2; round++ {
		pid := ownedModulePID(t, ctx, observer)
		var terminated bool
		// PID 必须属于当前空测试库、持有唯一 advisory lock 且不是观察者；不允许终止其他服务会话。
		e = observer.QueryRow(ctx, "SELECT pg_terminate_backend($1) WHERE EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid=$1 AND datname=current_database() AND pid<>pg_backend_pid())", pid).Scan(&terminated)
		if e != nil || !terminated {
			t.Fatal("Owned lock session termination failed")
		}
		if e = state.Reinitialize(ctx); e != nil || !state.HasLock() {
			t.Fatal("Module reinitialization failed")
		}
		if ownedModulePID(t, ctx, observer) == pid || pool.Stat().AcquiredConns() != 1 {
			t.Fatal("Reinitialization kept dead or leaked module lease")
		}
		assertTestIdentity(t, identity, readTestIdentity(t, ctx, observer))
	}
	t.Log("Two terminated module sessions reinitialize with unchanged original identity")
	if _, e = os.Stat(previous); !os.IsNotExist(e) {
		t.Fatal("Reinitialization did not discard obsolete cache")
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if e = state.Reinitialize(cancelled); e == nil || state.HasLock() {
		t.Fatal("Cancelled reinitialization retained an active lock")
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("Cancelled reinitialization leaked a lease")
	}
	if e = state.Reinitialize(ctx); e != nil || !state.HasLock() {
		t.Fatal("Recovery after cancelled reinitialization failed")
	}
	assertTestIdentity(t, identity, readTestIdentity(t, ctx, observer))
	t.Log("Cancelled reinitialization releases resources and can recover")
	state.Close()
	state.Close()
	if state.HasLock() || pool.Stat().AcquiredConns() != 0 {
		t.Fatal("Close did not release current generation")
	}
	if e = state.Initialize(ctx); e == nil {
		t.Fatal("Closed state initialized again")
	}
	if e = state.Reinitialize(ctx); e == nil {
		t.Fatal("Closed state reinitialized again")
	}
	replacement := New(pool, path, "")
	defer replacement.Close()
	if e = replacement.Initialize(ctx); e != nil || !replacement.HasLock() {
		t.Fatal("New state could not acquire released lock")
	}
	assertTestIdentity(t, identity, readTestIdentity(t, ctx, observer))
	replacement.Close()
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("Final module lease count is not zero")
	}
	var locks int
	if e = observer.QueryRow(ctx, "SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a USING(pid) WHERE l.locktype='advisory' AND a.datname=current_database()").Scan(&locks); e != nil || locks != 0 {
		t.Fatal("Final advisory lock count is not zero")
	}
	t.Log("Close is final and idempotent; replacement state preserves identity and releases all locks")
}

// ownedModulePID 返回当前专用库唯一模块锁的真实 PID；查询不包含其他数据库和观察者自身。
func ownedModulePID(t *testing.T, ctx context.Context, pool *pgxpool.Pool) int32 {
	t.Helper()
	var count int
	var pid int32
	e := pool.QueryRow(ctx, "SELECT count(*),coalesce(min(a.pid),0) FROM pg_locks l JOIN pg_stat_activity a USING(pid) WHERE l.locktype='advisory' AND a.datname=current_database() AND a.pid<>pg_backend_pid()").Scan(&count, &pid)
	if e != nil || count != 1 || pid <= 0 {
		t.Fatal("Expected one owned module lock")
	}
	return pid
}

// readTestIdentity 只在内存读取原身份三键；错误与断言均不打印密钥内容。
func readTestIdentity(t *testing.T, ctx context.Context, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	rows, e := pool.Query(ctx, "SELECT key::text,value::text FROM futo_backups_config WHERE key IN('encryption-key','session-secret','installation-id')")
	if e != nil {
		t.Fatal("Identity read failed")
	}
	defer rows.Close()
	values := map[string]string{}
	for rows.Next() {
		var key, value string
		if e = rows.Scan(&key, &value); e != nil {
			t.Fatal("Identity decode failed")
		}
		values[key] = value
	}
	if rows.Err() != nil {
		t.Fatal("Identity iteration failed")
	}
	return values
}

// assertTestIdentity 比较实际键和值，不把预期值/实际值写入测试日志，避免披露安装秘密。
func assertTestIdentity(t *testing.T, expected, actual map[string]string) {
	t.Helper()
	if len(expected) != len(actual) {
		t.Fatal("Identity key set changed")
	}
	for key, value := range expected {
		if actual[key] != value {
			t.Fatal("Existing installation identity changed")
		}
	}
}
