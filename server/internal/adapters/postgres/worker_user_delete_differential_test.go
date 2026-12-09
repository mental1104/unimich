package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
)

// userDeletionBoundary 包装真实合成目录删除，记录调用顺序并注入明确目录/同步广播边界错误。
type userDeletionBoundary struct {
	root, name    string
	files         *storage.WorkerUserDirectories
	calls         []string
	notifications []any
	reads         int
}

// WorkerUserDeleteDays 记录配置边界读取，返回原夹具的 7 天等待；完整配置读写另有 UserDeleteCheck 实测。
func (b *userDeletionBoundary) WorkerUserDeleteDays(context.Context) (int, error) {
	b.reads++
	return 7, nil
}

// RemoveWorkerUserFolder 记录 user 的 folder 相对目录，非注入位置委托真实文件适配器，不伪造删除结果。
func (b *userDeletionBoundary) RemoveWorkerUserFolder(ctx context.Context, user ports.WorkerDeletingUser, folder ports.WorkerUserFolder) error {
	name := user.ID
	if folder == ports.WorkerUserLibrary && user.StorageLabel != nil && *user.StorageLabel != "" {
		name = *user.StorageLabel
	}
	b.calls = append(b.calls, filepath.Join(string(folder), name))
	if b.name == "fail-folder-"+strconv.Itoa(len(b.calls)) {
		return errors.New("user delete fixture folder failure")
	}
	return b.files.RemoveWorkerUserFolder(ctx, user, folder)
}

// NotifyWorkerUserDeleted 记录全客户端广播协议；同步失败保持原通知边界，不表示 Redis 故障注入。
func (b *userDeletionBoundary) NotifyWorkerUserDeleted(_ context.Context, id string) error {
	if b.name == "fail-notify" {
		return errors.New("user delete fixture notify failure")
	}
	b.notifications = append(b.notifications, map[string]any{"event": "on_user_delete", "data": []string{id}})
	return nil
}

// seedUserDeletionFiles 只创建本轮固定 root 的合成五目录、其他用户及外部库哨兵，返回任何写入错误。
func seedUserDeletionFiles(root, target, other, name string, label *string) error {
	if err := os.RemoveAll(root); err != nil {
		return err
	}
	for _, folder := range []string{"library", "upload", "profile", "thumbs", "encoded-video"} {
		leaf := target
		if folder == "library" && label != nil && *label != "" {
			leaf = *label
		}
		if name != "missing-folders" {
			dir := filepath.Join(root, folder, leaf)
			if err := os.MkdirAll(dir, 0700); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, "fixture.txt"), []byte(folder), 0600); err != nil {
				return err
			}
		}
		dir := filepath.Join(root, folder, other)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("keep"), 0600); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "external-library"), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, "external-library", "original.txt"), []byte("external original"), 0600); err != nil {
		return err
	}
	if name == "symlink" {
		dir := filepath.Join(root, "library", target)
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		return os.Symlink("../external-library", dir)
	}
	return nil
}

// snapshotUserDeletionFiles 在已验证的合成 root 中按字典序遍历，不跟随软链接，文件只记录内容摘要。
func snapshotUserDeletionFiles(root string) ([]any, error) {
	result := []any{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		item := map[string]any{"path": relative}
		if entry.Type()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			item["link"] = link
		} else if entry.IsDir() {
			item["directory"] = true
		} else {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(raw)
			item["sha256"] = hex.EncodeToString(sum[:])
		}
		result = append(result, item)
		return nil
	})
	return result, err
}

// TestWorkerUserDeletionAgainstTypeScript 的 t 对照真实数据库/合成文件终态及通知协议，所有 SQL 仅在隔离库执行。
func TestWorkerUserDeletionAgainstTypeScript(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_USER_DELETE_REFERENCE")
	if dsn == "" || path == "" || os.Getenv("UNIMICH_WORKER_USER_DELETE_TEST") != "isolated" {
		t.Skip("Run isolated user deletion differential")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Kind, Root, Target, Other, Now, StateSQL string
		Cases                                    []struct {
			Name, Setup string
			Label       *string
			Data        json.RawMessage
			Steps       []struct {
				Outcome, Error string
				Calls          []string
				Notifications  []any
				ConfigReads    int
				State          any
				Files          []any
			}
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.Kind != "original_worker_user_delete" || reference.Root != "/tmp/unimich-user-delete-media" || len(reference.Cases) != 24 {
		t.Fatal("Invalid user deletion reference")
	}
	defer os.RemoveAll(reference.Root)
	now, err := time.Parse(time.RFC3339Nano, reference.Now)
	if err != nil {
		t.Fatal(err)
	}
	files, err := storage.NewWorkerUserDirectories(reference.Root)
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if _, err := pool.Exec(ctx, fixture.Setup); err != nil {
				t.Fatal(err)
			}
			if err := seedUserDeletionFiles(reference.Root, reference.Target, reference.Other, fixture.Name, fixture.Label); err != nil {
				t.Fatal(err)
			}
			boundary := &userDeletionBoundary{root: reference.Root, name: fixture.Name, files: files}
			service := application.NewWorkerUserDeletion(boundary, NewIdentityStore(pool), boundary, boundary, func() time.Time { return now })
			for _, step := range fixture.Steps {
				boundary.calls = []string{}
				boundary.notifications = []any{}
				boundary.reads = 0
				outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "UserDelete", Data: fixture.Data})
				message := ""
				if err != nil {
					message = err.Error()
				}
				if string(outcome) != step.Outcome || message != step.Error {
					t.Fatalf("Outcome mismatch: %q/%q want %q/%q", outcome, message, step.Outcome, step.Error)
				}
				if !reflect.DeepEqual(boundary.calls, step.Calls) || boundary.reads != step.ConfigReads || !reflect.DeepEqual(deletionJSON(t, boundary.notifications), step.Notifications) {
					t.Fatalf("Boundary mismatch: %v/%v/%d", boundary.calls, boundary.notifications, boundary.reads)
				}
				var state json.RawMessage
				if err := pool.QueryRow(ctx, reference.StateSQL).Scan(&state); err != nil {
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
					t.Fatalf("File state mismatch: %v want %v", actual, step.Files)
				}
			}
		})
	}
}
