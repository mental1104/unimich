package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// migrationFileProbe 委托全部真实文件操作，仅腐坏复制和旧路径unlink故障是明确的边界注入。
type migrationFileProbe struct {
	storage.WorkerFileMigrationFiles
	corrupt, unlinkFailure bool
	old                    string
}

// CopyWorkerFile 完成真实EXDEV复制后按场景追加合成字节，验证长度不符不会删除旧文件或更新路径。
func (p migrationFileProbe) CopyWorkerFile(ctx context.Context, old, next string) error {
	if err := p.WorkerFileMigrationFiles.CopyWorkerFile(ctx, old, next); err != nil {
		return err
	}
	if p.corrupt {
		file, err := os.OpenFile(next, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_, writeErr := file.WriteString("corrupt")
		closeErr := file.Close()
		return errors.Join(writeErr, closeErr)
	}
	return nil
}

// UnlinkWorkerFile 只在指定旧文件注入EACCES，其他删除仍执行原文件适配。
func (p migrationFileProbe) UnlinkWorkerFile(ctx context.Context, path string) error {
	if p.unlinkFailure && path == p.old {
		return &os.PathError{Op: "unlink", Path: path, Err: syscall.EACCES}
	}
	return p.WorkerFileMigrationFiles.UnlinkWorkerFile(ctx, path)
}

// migrationJobsProbe 在明确批次注入入队故障，其余委托真实BullMQ；禁用场景不启用这个故障。
type migrationJobsProbe struct {
	*jobqueue.WorkerFileMigrationProducer
	batch, failBatch int
}

// QueueWorkerMigrationAssets 记录原addBulk批次数，不给单资产添加不存在的三次重试。
func (p *migrationJobsProbe) QueueWorkerMigrationAssets(ctx context.Context, ids []string) error {
	p.batch++
	if p.failBatch == p.batch {
		return errors.New("file migration fixture enqueue failure")
	}
	return p.WorkerFileMigrationProducer.QueueWorkerMigrationAssets(ctx, ids)
}

// QueueWorkerMigrationPeople 延续相同批次计数后委托原每owner/group作业，无额外去重。
func (p *migrationJobsProbe) QueueWorkerMigrationPeople(ctx context.Context, people []ports.WorkerMigrationPerson) error {
	p.batch++
	if p.failBatch == p.batch {
		return errors.New("file migration fixture enqueue failure")
	}
	return p.WorkerFileMigrationProducer.QueueWorkerMigrationPeople(ctx, people)
}

// migrationTree 独立读取两个合成根，比较文件内容/模式/mtime且不跟随链接；读取不作为业务mock。
func migrationTree(t *testing.T) []map[string]any {
	t.Helper()
	result := []map[string]any{}
	for _, root := range []struct{ path, prefix string }{{"/tmp/unimich-worker-file-migration", "root"}, {"/dev/shm/unimich-worker-file-migration", "shm"}} {
		err := filepath.WalkDir(root.path, func(path string, entry os.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if path == root.path {
				return nil
			}
			relative, err := filepath.Rel(root.path, path)
			if err != nil {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			kind := "file"
			if entry.IsDir() {
				kind = "dir"
			} else if entry.Type()&os.ModeSymlink != 0 {
				kind = "link"
			}
			row := map[string]any{"path": root.prefix + "/" + filepath.ToSlash(relative), "type": kind}
			if kind == "link" {
				row["target"], err = os.Readlink(path)
				if err != nil {
					return err
				}
			}
			if kind == "file" {
				raw, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				hash := sha256.Sum256(raw)
				row["hash"] = hex.EncodeToString(hash[:])
				row["mode"] = uint32(info.Mode().Perm())
				row["mtime"] = info.ModTime().UnixMilli()
			}
			result = append(result, row)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i]["path"].(string) < result[j]["path"].(string) })
	return result
}

// migrationError 投影可跨语言比较的真实SQLSTATE/错误正文及文件系统errno，不修改生产错误。
func migrationError(err error) (string, string) {
	if err == nil {
		return "", ""
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code, pg.Message
	}
	for _, item := range []struct {
		err  error
		code string
	}{{syscall.ENOENT, "ENOENT"}, {syscall.ENOTDIR, "ENOTDIR"}, {syscall.EISDIR, "EISDIR"}, {syscall.EACCES, "EACCES"}, {syscall.EEXIST, "EEXIST"}, {syscall.EXDEV, "EXDEV"}} {
		if errors.Is(err, item.err) {
			return item.code, ""
		}
	}
	return "error", configurationError(err)
}

// TestWorkerFileMigrationProtocolCase 在t的专属库执行两个原语义步骤，独立核验SQL、真实作业和所有合成文件。
func TestWorkerFileMigrationProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_FILE_MIGRATION_TEST") != "isolated" {
		t.Skip("Run isolated file migration harness")
	}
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
	var reference struct {
		StateSQL string
		Cases    []struct {
			Name, Job, OldPath                   string
			Data                                 json.RawMessage
			Disabled, CorruptCopy, UnlinkFailure bool
			FailBatch                            int
			Steps                                []struct {
				Outcome, ErrorCode, ErrorMessage string
				State                            any
			}
		}
	}
	raw, err := os.ReadFile("/tmp/worker-file-migration-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_FILE_MIGRATION_CASE"))
	if err != nil || index < 0 || index >= len(reference.Cases) {
		t.Fatal("Invalid isolated case")
	}
	f := reference.Cases[index]
	store := NewIdentityStore(pool)
	info, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := jobqueue.NewWorkerFileMigrationProducer("127.0.0.1:6379", "", "", 0, !f.Disabled)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	jobs := &migrationJobsProbe{WorkerFileMigrationProducer: producer, failBatch: f.FailBatch}
	paths, err := storage.NewWorkerMediaPaths("/tmp/unimich-worker-file-migration")
	if err != nil {
		t.Fatal(err)
	}
	files := migrationFileProbe{corrupt: f.CorruptCopy, unlinkFailure: f.UnlinkFailure, old: f.OldPath}
	handler := application.NewWorkerFileMigration(store, info, jobs, files, paths)
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	queue, err := bullmq.NewQueue("migration", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	// canonical 只对齐JSON数字与RawMessage，不忽略状态、路径、选项或文件内容。
	canonical := func(v any) any {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var result any
		if err = json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	for step, want := range f.Steps {
		jobs.batch = 0
		outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "migration", Name: f.Job, Data: f.Data})
		code, message := migrationError(err)
		if string(outcome) != want.Outcome || code != want.ErrorCode || message != want.ErrorMessage {
			t.Fatalf("Migration %s step %d outcome=%q err=%s/%q want=%s/%s/%q", f.Name, step, outcome, code, message, want.Outcome, want.ErrorCode, want.ErrorMessage)
		}
		var state map[string]any
		var raw []byte
		if err = pool.QueryRow(ctx, reference.StateSQL).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, &state); err != nil {
			t.Fatal(err)
		}
		actualJobs, err := queue.Jobs(ctx, 0, -1, true, bullmq.StateWaiting)
		if err != nil {
			t.Fatal(err)
		}
		items := []any{}
		for _, job := range actualJobs {
			opts := canonical(job.Opts).(map[string]any)
			items = append(items, map[string]any{"name": job.Name, "data": json.RawMessage(job.Data), "attempts": opts["attempts"], "removeOnComplete": opts["removeOnComplete"], "removeOnFail": false})
		}
		state["jobs"] = items
		state["tree"] = migrationTree(t)
		if !reflect.DeepEqual(canonical(state), canonical(want.State)) {
			t.Fatalf("Migration state mismatch %s step %d: %s", f.Name, step, notificationFirstDifference("state", canonical(state), canonical(want.State)))
		}
		if pool.Stat().AcquiredConns() != 0 {
			t.Fatal("Migration store leaked a connection")
		}
	}
	fmt.Fprintf(os.Stdout, "File migration %s matched two real SQL/FS/queue steps\n", f.Name)
}
