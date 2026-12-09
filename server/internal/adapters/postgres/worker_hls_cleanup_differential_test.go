package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
)

// hlsDirectoryBoundary 委托真实目录适配器，仅对明确会话注入文件端口错误并线程安全记录调用。
type hlsDirectoryBoundary struct {
	root, media, temp string
	source            *storage.WorkerHLSDirectories
	fail, missing     bool
	mutex             sync.Mutex
	calls             []string
}

// hlsSnapshotMutationStore 在真实 SELECT 后安排一次数据库续期，验证原清理不重新检查过期条件。
type hlsSnapshotMutationStore struct {
	*WorkerHLSStore
	renew bool
}

// ExpiredWorkerHLSSessions 保留真实 now 查询结果，renew 时在返回应用前写入未来租期，模拟选中后的心跳时序。
func (s *hlsSnapshotMutationStore) ExpiredWorkerHLSSessions(ctx context.Context, now time.Time) ([]ports.WorkerExpiredHLSSession, error) {
	rows, err := s.WorkerHLSStore.ExpiredWorkerHLSSessions(ctx, now)
	if err == nil && s.renew {
		_, err = s.pool.Exec(ctx, `UPDATE video_stream_session SET "expiresAt"=$1 WHERE id='40000000-0000-4000-8000-000000000001'`, now.Add(24*time.Hour))
	}
	return rows, workerStoreFailure(err)
}

// RemoveWorkerHLSSessionDirectory 记录 session 的真实路径选择；相对临时配置在路径计算时失败，不产生文件调用记录。
func (b *hlsDirectoryBoundary) RemoveWorkerHLSSessionDirectory(ctx context.Context, session ports.WorkerExpiredHLSSession) error {
	if b.temp != "" && !filepath.IsAbs(b.temp) {
		return b.source.RemoveWorkerHLSSessionDirectory(ctx, session)
	}
	base := filepath.Join(b.media, "encoded-video")
	if b.temp != "" {
		base = b.temp
	}
	full := filepath.Join(base, session.OwnerID, session.ID[:2], session.ID[2:4], session.ID)
	relative, err := filepath.Rel(b.root, full)
	if err != nil {
		return err
	}
	b.mutex.Lock()
	b.calls = append(b.calls, relative)
	b.mutex.Unlock()
	if strings.HasSuffix(session.ID, "000000000001") {
		if b.fail {
			return errors.New("hls fixture directory failure")
		}
		if b.missing {
			return os.ErrNotExist
		}
	}
	return b.source.RemoveWorkerHLSSessionDirectory(ctx, session)
}

// seedHLSCleanupFiles 仅重建本轮固定 root 下八个合成缓存及原片/长期视频/外部哨兵。
func seedHLSCleanupFiles(root, media string, temp, missing, link bool) error {
	if err := os.RemoveAll(root); err != nil {
		return err
	}
	owner, other := "20000000-0000-4000-8000-000000000001", "20000000-0000-4000-8000-000000000002"
	for n := 1; n <= 8; n++ {
		id := "40000000-0000-4000-8000-" + fmtHLSID(n)
		user := owner
		if n == 4 || n == 5 || n == 6 || n == 8 {
			user = other
		}
		base := filepath.Join(media, "encoded-video")
		if temp {
			base = filepath.Join(root, "temp")
		}
		dir := filepath.Join(base, user, id[:2], id[2:4], id)
		if !missing {
			if err := os.MkdirAll(dir, 0700); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, "segment.m4s"), []byte("segment-"+string(rune('0'+n))), 0600); err != nil {
				return err
			}
		}
		if link && n == 1 {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
				return err
			}
			if err := os.Symlink(filepath.Join(root, "external"), dir); err != nil {
				return err
			}
		}
	}
	for path, content := range map[string]string{filepath.Join(root, "external", "keep.txt"): "external", filepath.Join(media, "upload", "original.jpg"): "original", filepath.Join(media, "encoded-video", owner, "normal-video.mp4"): "long-term"} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			return err
		}
	}
	return nil
}

// fmtHLSID 返回 n 的十二位合成 UUID 尾部；n 只来自固定的 1..8 循环。
func fmtHLSID(n int) string { return "00000000000" + string(rune('0'+n)) }

// TestWorkerHLSCleanupAgainstTypeScript 的 t 核对原真实服务/锁/仓库的数据库、合成文件及失败重入终态。
func TestWorkerHLSCleanupAgainstTypeScript(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_HLS_CLEANUP_REFERENCE")
	if dsn == "" || path == "" || os.Getenv("UNIMICH_WORKER_HLS_CLEANUP_TEST") != "isolated" {
		t.Skip("Run isolated HLS cleanup differential")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	cfg.MaxConns = 4
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// 独立控制会话不能复用被测池连接，否则重入 advisory lock 可能掩盖锁泄漏。
	control, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close(ctx)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Kind, Root, Media, Now, StateSQL, QueryFailSetup, QueryFailRestore string
		Cases                                                              []struct {
			Name, Setup, TempDir                                            string
			Temp, MissingDirs, Link, DirError, DirENOENT, QueryError, Renew bool
			Steps                                                           []struct {
				Error, Outcome string
				Calls          []string
				State          any
				Files          []any
			}
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.Kind != "original_worker_hls_cleanup" || reference.Root != "/tmp/unimich-hls-cleanup" || reference.Media != reference.Root+"/media" || len(reference.Cases) != 13 {
		t.Fatal("Invalid HLS cleanup reference")
	}
	defer os.RemoveAll(reference.Root)
	now, err := time.Parse(time.RFC3339Nano, reference.Now)
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if _, err := control.Exec(ctx, fixture.Setup); err != nil {
				t.Fatal(err)
			}
			if err := seedHLSCleanupFiles(reference.Root, reference.Media, fixture.Temp, fixture.MissingDirs, fixture.Link); err != nil {
				t.Fatal(err)
			}
			store := &hlsSnapshotMutationStore{WorkerHLSStore: NewWorkerHLSStore(pool), renew: fixture.Renew}
			files := &hlsDirectoryBoundary{root: reference.Root, media: reference.Media, temp: fixture.TempDir, source: storage.NewWorkerHLSDirectories(reference.Media, fixture.TempDir), fail: fixture.DirError, missing: fixture.DirENOENT}
			service := application.NewWorkerHLSCleanup(store, files, func() time.Time { return now })
			for _, step := range fixture.Steps {
				files.calls = []string{}
				if fixture.QueryError {
					if _, err := control.Exec(ctx, reference.QueryFailSetup); err != nil {
						t.Fatal(err)
					}
				}
				outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "HlsSessionCleanup"})
				message := ""
				if err != nil {
					message = err.Error()
				}
				if fixture.QueryError {
					if _, err := control.Exec(ctx, reference.QueryFailRestore); err != nil {
						t.Fatal(err)
					}
				}
				if message != step.Error || string(outcome) != step.Outcome {
					t.Fatalf("HLS result mismatch: %q %q want %q %q", outcome, message, step.Outcome, step.Error)
				}
				sort.Strings(files.calls)
				if !reflect.DeepEqual(files.calls, step.Calls) {
					t.Fatalf("Directory calls mismatch: %v want %v", files.calls, step.Calls)
				}
				var state json.RawMessage
				if err := control.QueryRow(ctx, reference.StateSQL).Scan(&state); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(deletionJSON(t, state), step.State) {
					t.Fatalf("Database state mismatch: %s", state)
				}
				actual, err := snapshotUserDeletionFiles(reference.Root)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(actual, step.Files) {
					t.Fatalf("HLS file state mismatch: %v want %v", actual, step.Files)
				}
				var available bool
				if err := control.QueryRow(ctx, "SELECT pg_try_advisory_lock(850)").Scan(&available); err != nil || !available {
					t.Fatalf("HLS lock leaked: %v %v", available, err)
				}
				if _, err := control.Exec(ctx, "SELECT pg_advisory_unlock(850)"); err != nil {
					t.Fatal(err)
				}
				if pool.Stat().AcquiredConns() != 0 {
					t.Fatal("HLS cleanup leaked pooled connection")
				}
			}
		})
	}
}
