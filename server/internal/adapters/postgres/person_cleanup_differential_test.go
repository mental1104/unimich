//go:build unix

package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
)

// personCleanupState 表示数据库和派生文件的独立终态；nullable 面孔组显式保留 NULL。
type personCleanupState struct {
	People []struct {
		OwnerID string `json:"ownerId"`
		GroupID string `json:"personGroupId"`
		Path    string `json:"thumbnailPath"`
	} `json:"people"`
	Groups   []string `json:"groups"`
	Clusters []string `json:"clusters"`
	Shares   []struct {
		By      string `json:"sharedById"`
		With    string `json:"sharedWithId"`
		GroupID string `json:"personGroupId"`
	} `json:"shares"`
	Faces []struct {
		ID      int     `json:"id"`
		GroupID *string `json:"personGroupId"`
	} `json:"faces"`
	Files []struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
		Kind   string `json:"kind,omitempty"`
	} `json:"files"`
}

// personFixtureFiles 仅在 failPath 上注入与原端口一致的故障，其余走真实 WorkerPersonFiles。
type personFixtureFiles struct {
	actual   ports.PersonFiles
	failPath string
}

// RemovePersonThumbnail 保留 owner/group/path 的真实删除；仅显式合成 failPath 返回预期错误。
func (f personFixtureFiles) RemovePersonThumbnail(ctx context.Context, owner, group, path string) error {
	if f.failPath != "" && path == f.failPath {
		return errors.New("person fixture file failure")
	}
	return f.actual.RemovePersonThumbnail(ctx, owner, group, path)
}

// readPersonCleanupState 在 ctx 下从 pool 回读关系，并在固定测试 root 上核验 files 的内容摘要。
// t 接收查询/读取失败；files 只含受控相对路径，禁止逃出本轮临时目录。
func readPersonCleanupState(t *testing.T, ctx context.Context, pool *pgxpool.Pool, root string, files []string) personCleanupState {
	t.Helper()
	var raw []byte
	err := pool.QueryRow(ctx, `SELECT json_build_object(
'people',COALESCE((SELECT json_agg(v ORDER BY "ownerId","personGroupId") FROM (SELECT "ownerId","personGroupId","thumbnailPath" FROM person) v),'[]'::json),
'groups',COALESCE((SELECT json_agg(id ORDER BY id) FROM person_group),'[]'::json),
'clusters',COALESCE((SELECT json_agg(id ORDER BY id) FROM cluster_group),'[]'::json),
'shares',COALESCE((SELECT json_agg(v ORDER BY "sharedById","sharedWithId","personGroupId") FROM (SELECT "sharedById","sharedWithId","personGroupId" FROM person_user) v),'[]'::json),
'faces',COALESCE((SELECT json_agg(v ORDER BY id) FROM (SELECT id,"personGroupId" FROM asset_face) v),'[]'::json))`).Scan(&raw)
	if err != nil {
		t.Fatal(err)
	}
	var state personCleanupState
	if err = json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	state.Files = make([]struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
		Kind   string `json:"kind,omitempty"`
	}, 0)
	for _, relative := range files {
		if !filepath.IsLocal(relative) {
			t.Fatal("Non-local fixture file")
		}
		info, err := os.Lstat(filepath.Join(root, relative))
		if err == nil && info.IsDir() {
			state.Files = append(state.Files, struct {
				Path   string `json:"path"`
				SHA256 string `json:"sha256"`
				Kind   string `json:"kind,omitempty"`
			}{relative, "", "directory"})
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, relative))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(content)
		state.Files = append(state.Files, struct {
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
			Kind   string `json:"kind,omitempty"`
		}{relative, hex.EncodeToString(hash[:]), ""})
	}
	sort.Slice(state.Files, func(i, j int) bool { return state.Files[i].Path < state.Files[j].Path })
	return state
}

// TestPersonCleanupAgainstTypeScript 在专属库和固定合成根目录对照原人物服务、仓库及文件适配器。
// 每步实际自动提交，注入删除/文件/组/聚类错误后重跑；不使用生产挂载或配置。
func TestPersonCleanupAgainstTypeScript(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_PERSON_REFERENCE")
	if dsn == "" || path == "" {
		t.Skip("Run isolated person cleanup harness")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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
		Kind  string
		Cases []struct {
			Name, Setup, FailPath, Symlink, Directory string
			Files, Missing                            []string
			Steps                                     []struct {
				Outcome, Error string
				State          personCleanupState
			}
		}
	}
	if err = json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.Kind != "original_person_cleanup" || len(reference.Cases) != 16 {
		t.Fatal("Invalid original person reference")
	}
	const root = "/tmp/unimich-person-cleanup-files"
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir("/tmp"); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(previous)
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if err := os.RemoveAll(root); err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(root)
			for _, relative := range fixture.Files {
				if !filepath.IsLocal(relative) {
					t.Fatal("Non-local fixture file")
				}
				name := filepath.Join(root, relative)
				if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte("synthetic:"+relative), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, relative := range fixture.Missing {
				if !filepath.IsLocal(relative) {
					t.Fatal("Non-local missing fixture")
				}
				if err := os.Remove(filepath.Join(root, relative)); err != nil {
					t.Fatal(err)
				}
			}
			if fixture.Directory != "" {
				if !filepath.IsLocal(fixture.Directory) {
					t.Fatal("Non-local directory fixture")
				}
				name := filepath.Join(root, fixture.Directory)
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(name, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if fixture.Symlink != "" {
				if !filepath.IsLocal(fixture.Symlink) {
					t.Fatal("Non-local symlink fixture")
				}
				name := filepath.Join(root, fixture.Symlink)
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(root, "upload/keep-original.jpg"), name); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := pool.Exec(ctx, fixture.Setup); err != nil {
				t.Fatal(err)
			}
			files, err := storage.NewWorkerPersonFiles(root)
			if err != nil {
				t.Fatal(err)
			}
			defer files.Close()
			service := application.NewPersonCleanup(NewIdentityStore(pool), personFixtureFiles{actual: files, failPath: fixture.FailPath})
			if len(fixture.Steps) != 2 {
				t.Fatal("Person reference missing repeat step")
			}
			for _, step := range fixture.Steps {
				outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: "PersonCleanup", Queue: "backgroundTask"})
				message := ""
				if err != nil {
					message = err.Error()
				}
				if string(outcome) != step.Outcome || message != step.Error {
					t.Fatalf("Person result mismatch: %q %q, want %q %q", outcome, message, step.Outcome, step.Error)
				}
				if actual := readPersonCleanupState(t, ctx, pool, root, fixture.Files); !reflect.DeepEqual(actual, step.State) {
					t.Fatalf("Person state mismatch: got %+v, want %+v", actual, step.State)
				}
			}
		})
	}
}
