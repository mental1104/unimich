package backup

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/schedule"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// databaseBackupReference 保存冻结源方法的真实文件/恢复结果和固定规则输入，不复用被测业务算法生成期望。
type databaseBackupReference struct {
	Cases []struct {
		Name, Now, Filename                   string
		MissingDirectory, Reconfigure, Cancel bool
		Connection                            struct {
			Username, Password, Host, Database string
			Port                               uint16
		}
		Steps []struct {
			Outcome, Error string
			Deleted        []string
			State          json.RawMessage
		}
	}
	Launches []struct {
		Version    string
		Connection struct {
			ConnectionType, Username, Password, Host, Database, URL string
			Port                                                    uint16
		}
		Value json.RawMessage
		Error string
	}
	CompressionCases []struct {
		Available   bool
		Parallelism int
		Command     string
		Args        []string
	}
	CronCases []struct{ Expression, Date, Zone, Next string }
}

// loadWorkerDatabaseBackupReference 要求显式隔离标记，读取本轮原方法证据，t管理失败报告。
func loadWorkerDatabaseBackupReference(t *testing.T) databaseBackupReference {
	t.Helper()
	if os.Getenv("UNIMICH_WORKER_DATABASE_BACKUP_TEST") != "isolated" {
		t.Skip("Run isolated database backup harness")
	}
	raw, err := os.ReadFile("/tmp/worker-database-backup-original.json")
	if err != nil {
		t.Fatal(err)
	}
	var result databaseBackupReference
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// backupObservedFiles 记录真实unlink尝试顺序；正常操作委托既有根约束/Sync输出，不生成虚拟备份。
type backupObservedFiles struct {
	*storage.WorkerDatabaseBackupFiles
	deleted []string
}

// DiscardDatabaseDump 在ctx下记录本轮失败临时名，然后实际清理；记录包含原unlink的ENOENT尝试。
func (p *backupObservedFiles) DiscardDatabaseDump(ctx context.Context, name string) error {
	p.deleted = append(p.deleted, name+".tmp")
	return p.WorkerDatabaseBackupFiles.DiscardDatabaseDump(ctx, name)
}

// DeleteDatabaseDumpFiles 在ctx下按names顺序执行，失败仅保留真实已尝试前缀。
func (p *backupObservedFiles) DeleteDatabaseDumpFiles(ctx context.Context, names []string) error {
	for _, name := range names {
		p.deleted = append(p.deleted, name)
		if err := p.WorkerDatabaseBackupFiles.DeleteDatabaseDumpFiles(ctx, []string{name}); err != nil {
			return err
		}
	}
	return nil
}

// backupCanonical 保留嵌套原JSON字段与数组顺序，把驱动整数类型统一为JSON数字。
func backupCanonical(t *testing.T, value any) any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var result any
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// workerBackupSnapshot 只读取固定合成根；新dump必须真解压并以psql恢复到独立随机库再回读payload。
func workerBackupSnapshot(t *testing.T, ctx context.Context, pool *pgxpool.Pool, filename string, missing bool) map[string]any {
	t.Helper()
	root := "/tmp/unimich-worker-database-backup/backups"
	out := []any{}
	if missing {
		return map[string]any{"files": out, "missing": true}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		stat, err := os.Lstat(filepath.Join(root, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		row := map[string]any{"name": entry.Name()}
		if stat.IsDir() {
			row["directory"] = true
			out = append(out, row)
			continue
		}
		row["mode"] = int(stat.Mode().Perm())
		data, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if entry.Name() == filename {
			reader, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			sql, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			token := make([]byte, 6)
			if _, err := rand.Read(token); err != nil {
				t.Fatal(err)
			}
			database := "unimich_worker_restore_go_" + hex.EncodeToString(token)
			if _, err := pool.Exec(ctx, `CREATE DATABASE "`+database+`"`); err != nil {
				t.Fatal(err)
			}
			restoreCfg := pool.Config().ConnConfig.Copy()
			restoreCfg.Database = database
			// 恢复只允许本轮随机库，子进程不接受真实配置或生产目标；失败也删除该专属库。
			func() {
				defer func() {
					cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					if _, err := pool.Exec(cleanup, `DROP DATABASE "`+database+`"`); err != nil {
						t.Error(err)
					}
				}()
				command := exec.CommandContext(ctx, "/usr/lib/postgresql/16/bin/psql", "--username", restoreCfg.User, "--host", restoreCfg.Host, "--port", strconv.Itoa(int(restoreCfg.Port)), "--dbname", database, "--set", "ON_ERROR_STOP=on")
				command.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + restoreCfg.Password}
				command.Stdin = bytes.NewReader(sql)
				stderr := &bytes.Buffer{}
				command.Stderr = stderr
				if err := command.Run(); err != nil {
					t.Fatalf("Restore synthetic backup: %v %s", err, stderr)
				}
				restored, err := pgx.ConnectConfig(ctx, restoreCfg)
				if err != nil {
					t.Fatal(err)
				}
				defer restored.Close(context.Background())
				var payload []byte
				if err := restored.QueryRow(ctx, `SELECT jsonb_agg(jsonb_build_object('id',id,'value',value)ORDER BY id)FROM fixture_payload`).Scan(&payload); err != nil {
					t.Fatal(err)
				}
				row["restored"] = json.RawMessage(payload)
				row["gzip"] = true
			}()
		} else {
			sum := sha256.Sum256(data)
			row["sha256"] = hex.EncodeToString(sum[:])
		}
		out = append(out, row)
	}
	return map[string]any{"files": out, "missing": false}
}

// TestWorkerDatabaseBackupProtocolCase 对照原两次真实dump/压缩/保留/错误终态，之后由独立Node再恢复核验。
func TestWorkerDatabaseBackupProtocolCase(t *testing.T) {
	reference := loadWorkerDatabaseBackupReference(t)
	if len(reference.Cases) != 15 {
		t.Fatal("Incomplete database backup reference")
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_DATABASE_BACKUP_CASE"))
	if err != nil || index < 0 || index >= len(reference.Cases) {
		t.Fatal("Invalid database backup case")
	}
	f := reference.Cases[index]
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	cfg.MaxConns = 4
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := postgres.NewWorkerDatabaseBackupStore(pool)
	defer store.Close()
	info, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	media, err := storage.NewMediaFiles("/tmp/unimich-worker-database-backup", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer media.Close()
	files := &backupObservedFiles{WorkerDatabaseBackupFiles: storage.NewWorkerDatabaseBackupFiles(media)}
	now, err := time.Parse(time.RFC3339Nano, f.Now)
	if err != nil {
		t.Fatal(err)
	}
	connection := ports.WorkerDatabaseBackupConnection{Username: f.Connection.Username, Password: f.Connection.Password, Host: f.Connection.Host, Port: f.Connection.Port, Database: f.Connection.Database}
	runner := NewWorkerDatabaseDump(connection, store, files, "/tmp/unimich-worker-database-backup", func() time.Time { return now })
	handler := application.NewWorkerDatabaseBackup(runner, info, files)
	for step, want := range f.Steps {
		files.deleted = []string{}
		callCtx := ctx
		var release func()
		if f.Cancel {
			lock, err := pool.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := lock.Exec(ctx, "BEGIN;LOCK fixture_payload IN ACCESS EXCLUSIVE MODE"); err != nil {
				t.Fatal(err)
			}
			child, stop := context.WithTimeout(ctx, 100*time.Millisecond)
			callCtx = child
			release = func() { stop(); _, _ = lock.Exec(ctx, "ROLLBACK"); lock.Release() }
		}
		outcome, err := handler.HandleWorkerJob(callCtx, ports.QueuedJob{Queue: "backupDatabase", Name: "DatabaseBackup"})
		if release != nil {
			release()
		}
		if string(outcome) != want.Outcome || (err != nil) != (want.Error != "") {
			t.Fatalf("Backup %s step%d outcome=%q error=%v want=%q %q", f.Name, step, outcome, err, want.Outcome, want.Error)
		}
		if !reflect.DeepEqual(files.deleted, want.Deleted) {
			t.Fatalf("Backup %s delete sequence got=%v want=%v", f.Name, files.deleted, want.Deleted)
		}
		state := workerBackupSnapshot(t, ctx, pool, f.Filename, f.MissingDirectory)
		if !reflect.DeepEqual(backupCanonical(t, state), backupCanonical(t, want.State)) {
			got, _ := json.Marshal(state)
			t.Fatalf("Backup %s state got=%s want=%s", f.Name, got, want.State)
		}
		var active int
		if err := pool.QueryRow(ctx, `SELECT count(*)FROM pg_stat_activity WHERE datname=current_database()AND application_name='pg_dump'`).Scan(&active); err != nil || active != 0 {
			t.Fatalf("Leaked pg_dump backend: %d %v", active, err)
		}
		if step == 0 && f.Reconfigure {
			if _, err := pool.Exec(ctx, `UPDATE system_metadata SET value='{"backup":{"database":{"keepLastAmount":0}}}'::jsonb`); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("Backup %s matched two backup scenarios; published dumps restored", f.Name)
}

// TestWorkerDatabaseBackupRulesAgainstTypeScript 比较原版本筛选/argv/压缩器选择与真实CronTime未来日期，规则不访问生产配置。
func TestWorkerDatabaseBackupRulesAgainstTypeScript(t *testing.T) {
	reference := loadWorkerDatabaseBackupReference(t)
	for _, f := range reference.Launches {
		connection := ports.WorkerDatabaseBackupConnection{URL: f.Connection.URL, Username: f.Connection.Username, Password: f.Connection.Password, Host: f.Connection.Host, Database: f.Connection.Database, Port: f.Connection.Port}
		actual, err := BuildWorkerDatabaseBackupLaunch(connection, f.Version)
		message := ""
		if err != nil {
			message = err.Error()
		}
		if message != f.Error {
			t.Fatalf("Backup version error got=%q want=%q", message, f.Error)
		}
		if err == nil {
			value := map[string]any{"bin": actual.Binary, "args": actual.Arguments, "databaseUsername": actual.Username, "databasePassword": actual.Password, "databaseVersion": actual.Version, "databaseMajorVersion": actual.Major}
			if !reflect.DeepEqual(backupCanonical(t, value), backupCanonical(t, f.Value)) {
				t.Fatalf("Backup launch mismatch version=%q got=%v want=%s", f.Version, value, f.Value)
			}
		}
	}
	for _, f := range reference.CompressionCases {
		runner := &WorkerDatabaseDump{lookPath: func(string) (string, error) {
			if f.Available {
				return "/usr/bin/pigz", nil
			}
			return "", errors.New("missing")
		}, parallelism: func() int { return f.Parallelism }}
		command, args := runner.CompressionCommand()
		if command != f.Command || !reflect.DeepEqual(args, f.Args) {
			t.Fatalf("Backup compression mismatch: %s %v", command, args)
		}
	}
	for _, f := range reference.CronCases {
		after, err := time.Parse(time.RFC3339Nano, f.Date)
		if err != nil {
			t.Fatal(err)
		}
		zone, zoneErr := time.LoadLocation(f.Zone)
		if zoneErr != nil {
			t.Fatal(zoneErr)
		}
		next, err := schedule.NextWorkerDatabaseBackupTick(after.In(zone), f.Expression)
		if err != nil || next.UTC().Format("2006-01-02T15:04:05.000Z") != f.Next {
			t.Fatalf("Backup cron mismatch %s %s got=%v err=%v want=%s", f.Expression, f.Date, next, err, f.Next)
		}
	}
	t.Logf("Matched %d launch, %d compression and %d cron original rules", len(reference.Launches), len(reference.CompressionCases), len(reference.CronCases))
}
