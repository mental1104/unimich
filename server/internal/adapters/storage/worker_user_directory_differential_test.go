//go:build unix

package storage_test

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
	"testing"

	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/ports"
)

// userDirectorySeed 是本轮合成文件、目录或叶子链接，不含生产路径。
type userDirectorySeed struct{ Path, Kind, Content, Target string }

// userDirectoryMode 记录权限注入位置和 mode，恢复读取仅用于快照/清理。
type userDirectoryMode struct {
	Path string
	Mode uint32
}

// userDirectoryPermissions 对 root 下明确 entries 设置权限；restore 时恢复读取，缺失路径忽略。
func userDirectoryPermissions(root string, entries []userDirectoryMode, restore bool) error {
	for _, entry := range entries {
		mode := os.FileMode(entry.Mode)
		if restore {
			mode = 0700
		}
		if err := os.Chmod(filepath.Join(root, entry.Path), mode); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// userDirectorySnapshot 在 root 内有序读取合成文件摘要，不跟随软链接或读取宿主挂载。
func userDirectorySnapshot(root string) ([]any, error) {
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
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			item["link"] = target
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

// TestWorkerUserDirectoryAgainstTypeScript 的 t 对照原非 root fs.rm 的真实错误文本和两轮文件终态。
func TestWorkerUserDirectoryAgainstTypeScript(t *testing.T) {
	path := os.Getenv("UNIMICH_WORKER_USER_DIRECTORY_REFERENCE")
	if path == "" || os.Getenv("UNIMICH_WORKER_USER_DIRECTORY_TEST") != "isolated" {
		t.Skip("Run isolated user directory filesystem harness")
	}
	if os.Getuid() != 65534 {
		t.Fatal("Non-root fixture required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Kind, Root, ID string
		Cases          []struct {
			Name  string
			Label *string
			Seeds []userDirectorySeed
			Modes []userDirectoryMode
			Steps []struct {
				Error string
				Files []any
			}
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.Kind != "original_worker_user_directory" || reference.Root != "/tmp/unimich-user-directory-fixture" || len(reference.Cases) != 13 {
		t.Fatal("Invalid user directory reference")
	}
	files, err := storage.NewWorkerUserDirectories(reference.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(reference.Root)
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if err := os.RemoveAll(reference.Root); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(reference.Root, 0700); err != nil {
				t.Fatal(err)
			}
			for _, seed := range fixture.Seeds {
				full := filepath.Join(reference.Root, seed.Path)
				if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
					t.Fatal(err)
				}
				var err error
				switch seed.Kind {
				case "dir":
					err = os.MkdirAll(full, 0700)
				case "link":
					err = os.Symlink(seed.Target, full)
				case "file":
					err = os.WriteFile(full, []byte(seed.Content), 0600)
				default:
					t.Fatal("Unknown seed kind")
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			defer userDirectoryPermissions(reference.Root, fixture.Modes, true)
			for _, step := range fixture.Steps {
				if err := userDirectoryPermissions(reference.Root, fixture.Modes, false); err != nil {
					t.Fatal(err)
				}
				err := files.RemoveWorkerUserFolder(context.Background(), ports.WorkerDeletingUser{ID: reference.ID, StorageLabel: fixture.Label}, ports.WorkerUserLibrary)
				message := ""
				if err != nil {
					message = err.Error()
				}
				if err := userDirectoryPermissions(reference.Root, fixture.Modes, true); err != nil {
					t.Fatal(err)
				}
				if message != step.Error {
					t.Fatalf("Filesystem error mismatch: %q want %q", message, step.Error)
				}
				actual, err := userDirectorySnapshot(reference.Root)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(actual, step.Files) {
					t.Fatalf("Filesystem state mismatch: %v want %v", actual, step.Files)
				}
			}
		})
	}
}
