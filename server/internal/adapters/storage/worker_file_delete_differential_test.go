//go:build unix

package storage_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
)

// deletionSeed 是固定临时目录的合成种子；mode=nil 沿用普通文件/目录默认权限。
type deletionSeed struct {
	Path, Kind, Content, Link string
	Mode                      *uint32
}

// deletionNodeState 表示文件/链接/目录及不可访问状态；不依赖目录遍历发现目标。
type deletionNodeState struct {
	Path   string  `json:"path"`
	Kind   string  `json:"kind"`
	Mode   *uint32 `json:"mode,omitempty"`
	SHA256 string  `json:"sha256,omitempty"`
	Link   string  `json:"link,omitempty"`
	Error  string  `json:"error,omitempty"`
}

// restoreDeletionSeeds 在清理合成夹具前恢复目录访问，不改变已记录的比较结果。
func restoreDeletionSeeds(seeds []deletionSeed) {
	for _, seed := range seeds {
		if seed.Kind == "directory" {
			_ = os.Chmod(seed.Path, 0700)
		}
	}
}

// deletionErrno 将实际文件操作错误转成 Node errno 名，缺失和权限错误显式保留。
func deletionErrno(err error) string {
	var number syscall.Errno
	if errors.As(err, &number) {
		return unix.ErrnoName(number)
	}
	return err.Error()
}

// snapshotDeletionSeeds 按 seeds 原顺序回读真实终态；t 接收无法表达的编码失败，不扫描其他目录。
func snapshotDeletionSeeds(seeds []deletionSeed) []deletionNodeState {
	result := []deletionNodeState{}
	for _, seed := range seeds {
		state := deletionNodeState{Path: seed.Path}
		info, err := os.Lstat(seed.Path)
		if err == nil {
			mode := uint32(info.Mode().Perm())
			state.Mode = &mode
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				state.Kind = "symlink"
				state.Link, err = os.Readlink(seed.Path)
			case info.IsDir():
				state.Kind = "directory"
			default:
				state.Kind = "file"
				var content []byte
				content, err = os.ReadFile(seed.Path)
				if err == nil {
					hash := sha256.Sum256(content)
					state.SHA256 = hex.EncodeToString(hash[:])
				}
			}
		}
		if err != nil {
			kind := "error"
			if errors.Is(err, os.ErrNotExist) {
				kind = "missing"
			}
			state = deletionNodeState{Path: seed.Path, Kind: kind, Error: deletionErrno(err)}
		}
		result = append(result, state)
	}
	return result
}

// TestWorkerFileDeleteAgainstTypeScript 在非 root、显式隔离容器上核验原真实文件语义和任务结果。
// 根目录固定为本轮 /tmp 夹具，禁止作为宿主普通测试默认运行；所有种子最终清理。
func TestWorkerFileDeleteAgainstTypeScript(t *testing.T) {
	path := os.Getenv("UNIMICH_WORKER_FILE_DELETE_REFERENCE")
	if path == "" || os.Getenv("UNIMICH_WORKER_FILE_DELETE_TEST") != "isolated" {
		t.Skip("Run isolated file deletion harness")
	}
	if os.Geteuid() == 0 {
		t.Fatal("Non-root fixture required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Kind, Root, External string
		Cases                []struct {
			Name  string
			Seeds []deletionSeed
			Data  json.RawMessage
			Steps []struct {
				Outcome, Error string
				State          []deletionNodeState
			}
		}
	}
	if err = json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.Kind != "original_worker_file_delete" || reference.Root != "/tmp/unimich-file-delete-fixture" || reference.External != "/tmp/unimich-file-delete-external" || len(reference.Cases) != 25 {
		t.Fatal("Invalid file deletion reference")
	}
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(previous)
	service := application.NewWorkerFileDelete(storage.WorkerFiles{})
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if err := os.Chdir("/tmp"); err != nil {
				t.Fatal(err)
			}
			for _, root := range []string{reference.Root, reference.External} {
				if err := os.RemoveAll(root); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(root, 0755); err != nil {
					t.Fatal(err)
				}
			}
			defer func() {
				_ = os.Chdir("/tmp")
				restoreDeletionSeeds(fixture.Seeds)
				_ = os.RemoveAll(reference.Root)
				_ = os.RemoveAll(reference.External)
			}()
			for _, seed := range fixture.Seeds {
				if !filepath.IsAbs(seed.Path) {
					t.Fatal("Absolute fixture seed required")
				}
				if seed.Kind == "directory" {
					if err := os.MkdirAll(seed.Path, 0700); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, seed := range fixture.Seeds {
				if seed.Kind == "file" {
					if err := os.MkdirAll(filepath.Dir(seed.Path), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(seed.Path, []byte(seed.Content), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, seed := range fixture.Seeds {
				if seed.Kind == "symlink" {
					if err := os.Symlink(seed.Link, seed.Path); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, seed := range fixture.Seeds {
				if seed.Mode != nil {
					if err := os.Chmod(seed.Path, os.FileMode(*seed.Mode)); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := os.Chdir(reference.Root); err != nil {
				t.Fatal(err)
			}
			if len(fixture.Steps) != 2 {
				t.Fatal("File deletion repeat missing")
			}
			for _, step := range fixture.Steps {
				outcome, err := service.HandleWorkerJob(context.Background(), ports.QueuedJob{Name: "FileDelete", Queue: "backgroundTask", Data: fixture.Data})
				message := ""
				if err != nil {
					message = err.Error()
				}
				if string(outcome) != step.Outcome || message != step.Error {
					t.Fatalf("File task result mismatch: %q %q, want %q %q", outcome, message, step.Outcome, step.Error)
				}
				if actual := snapshotDeletionSeeds(fixture.Seeds); !reflect.DeepEqual(actual, step.State) {
					t.Fatalf("File state mismatch: got %+v, want %+v", actual, step.State)
				}
			}
		})
	}
}
