//go:build unix

package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
	"golang.org/x/sys/unix"
)

// TestWorkerDirectoryCancellationDrains 的 t 模拟四个已经进入内核的 unlink，验证取消后不开始第五个、且退出等它们结束。
// 只在 TempDir 删除 100 个合成文件；blocked 原语最终委托真实 unlink，检查真实残留数。
func TestWorkerDirectoryCancellationDrains(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "library", "fixture-user")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if err := os.WriteFile(filepath.Join(target, fmt.Sprintf("f%03d", i)), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := NewWorkerUserDirectories(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 100)
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	original := files.removal.unlink
	var attempts atomic.Int32
	files.removal.unlink = func(path string) error { attempts.Add(1); started <- struct{}{}; <-release; return original(path) }
	done := make(chan error, 1)
	go func() {
		done <- files.RemoveWorkerUserFolder(ctx, ports.WorkerDeletingUser{ID: "fixture-user"}, ports.WorkerUserLibrary)
	}()
	for i := 0; i < 4; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("Four in-flight calls not observed")
		}
	}
	cancel()
	select {
	case err := <-done:
		t.Fatalf("Removal returned before in-flight syscalls drained: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Lost cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Cancelled removal did not finish")
	}
	if attempts.Load() != 4 {
		t.Fatalf("Started new unlink after cancellation: %d", attempts.Load())
	}
	entries, err := os.ReadDir(target)
	if err != nil || len(entries) != 96 {
		t.Fatalf("Unexpected remaining files: %d %v", len(entries), err)
	}
}

// TestWorkerDirectoryCancellationDuringBackoff 的 t 确认定时退避可取消，取消后不开始下一次 rmdir。
func TestWorkerDirectoryCancellationDuringBackoff(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "library", "fixture-user")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	files, err := NewWorkerUserDirectories(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var attempts int
	files.removal.rmdir = func(string) error { attempts++; return unix.EBUSY }
	waiting := make(chan struct{})
	files.removal.wait = func(ctx context.Context, delay time.Duration) error {
		if delay != 100*time.Millisecond {
			return fmt.Errorf("unexpected backoff: %s", delay)
		}
		close(waiting)
		return waitWorkerRemovalRetry(ctx, time.Hour)
	}
	done := make(chan error, 1)
	go func() {
		done <- files.RemoveWorkerUserFolder(ctx, ports.WorkerDeletingUser{ID: "fixture-user"}, ports.WorkerUserLibrary)
	}()
	select {
	case <-waiting:
	case <-time.After(2 * time.Second):
		t.Fatal("Retry wait not reached")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Lost retry cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Retry timer did not cancel")
	}
	if attempts != 1 {
		t.Fatalf("Retried after cancellation: %d", attempts)
	}
}
