//go:build unix

package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
	"golang.org/x/sys/unix"
)

// TestWorkerDirectoryRetriesAgainstTypeScript 的 t 用同一 syscall/timer 边界注入核对原次数及退避，不冒充真实 OS 故障。
func TestWorkerDirectoryRetriesAgainstTypeScript(t *testing.T) {
	path := os.Getenv("UNIMICH_WORKER_DIRECTORY_RETRY_REFERENCE")
	if path == "" || os.Getenv("UNIMICH_WORKER_DIRECTORY_RETRY_TEST") != "isolated" {
		t.Skip("Run isolated directory retry differential")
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
			Name, Operation, Suffix, Code, Error string
			Remaining                            int
			Child, File                          bool
			Counts                               map[string]int
			Delays                               []int
			Files                                map[string]any
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.Kind != "original_worker_directory_retry" || reference.Root != "/tmp/unimich-directory-retry-fixture" || len(reference.Cases) != 12 {
		t.Fatal("Invalid retry reference")
	}
	defer os.RemoveAll(reference.Root)
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if err := os.RemoveAll(reference.Root); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(reference.Root, "library", reference.ID)
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(reference.Root, "keep.txt"), []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			if fixture.File {
				err = os.WriteFile(target, []byte("file"), 0600)
			} else {
				err = os.Mkdir(target, 0700)
				if err == nil && fixture.Child {
					err = os.WriteFile(filepath.Join(target, "child.txt"), []byte("child"), 0600)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			files, err := NewWorkerUserDirectories(reference.Root)
			if err != nil {
				t.Fatal(err)
			}
			counts, delays := map[string]int{}, []int{}
			remaining := fixture.Remaining
			// 同一场景只有一个失败节点；统计所有真正经过实现的原语，失败 errno 与原 Node 注入相同。
			injected := func(operation, path string) error {
				if path == target || len(path) > len(target) && path[:len(target)+1] == target+"/" {
					counts[operation+":"+path[len(target):]]++
				}
				if operation != fixture.Operation || path != target+fixture.Suffix || remaining == 0 {
					return nil
				}
				if remaining > 0 {
					remaining--
				}
				for _, code := range []unix.Errno{unix.EBUSY, unix.EMFILE, unix.ENFILE, unix.ENOTEMPTY, unix.EPERM, unix.EISDIR} {
					if unix.ErrnoName(code) == fixture.Code {
						return code
					}
				}
				t.Fatal("Unknown injected errno")
				return nil
			}
			r := files.removal
			stat, read, unlink, rmdir := r.stat, r.read, r.unlink, r.rmdir
			r.stat = func(path string) (os.FileInfo, error) {
				if err := injected("lstat", path); err != nil {
					return nil, err
				}
				return stat(path)
			}
			r.read = func(path string) ([]os.DirEntry, error) {
				if err := injected("readdir", path); err != nil {
					return nil, err
				}
				return read(path)
			}
			r.unlink = func(path string) error {
				if err := injected("unlink", path); err != nil {
					return err
				}
				return unlink(path)
			}
			r.rmdir = func(path string) error {
				if err := injected("rmdir", path); err != nil {
					return err
				}
				return rmdir(path)
			}
			r.wait = func(ctx context.Context, delay time.Duration) error {
				delays = append(delays, int(delay/time.Millisecond))
				return ctx.Err()
			}
			err = files.RemoveWorkerUserFolder(context.Background(), ports.WorkerDeletingUser{ID: reference.ID}, ports.WorkerUserLibrary)
			message := ""
			if err != nil {
				message = err.Error()
			}
			if message != fixture.Error || !reflect.DeepEqual(counts, fixture.Counts) || !reflect.DeepEqual(delays, fixture.Delays) {
				t.Fatalf("Retry mismatch: %q %v %v want %q %v %v", message, counts, delays, fixture.Error, fixture.Counts, fixture.Delays)
			}
			_, targetErr := os.Lstat(target)
			_, childErr := os.Lstat(target + "/child.txt")
			sentinel, err := os.ReadFile(filepath.Join(reference.Root, "keep.txt"))
			if err != nil {
				t.Fatal(err)
			}
			actual := map[string]any{"target": !errors.Is(targetErr, os.ErrNotExist), "child": !errors.Is(childErr, os.ErrNotExist) && !errors.Is(childErr, unix.ENOTDIR), "sentinel": string(sentinel)}
			if !reflect.DeepEqual(actual, fixture.Files) {
				t.Fatalf("File state mismatch: %v want %v", actual, fixture.Files)
			}
		})
	}
}
