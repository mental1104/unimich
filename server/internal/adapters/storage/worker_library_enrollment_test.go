package storage

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// enrollmentMatcher 拒绝初始化期间对普通照片进行规则检查；初始化后保留正常事件匹配。
type enrollmentMatcher struct{ initializing atomic.Bool }

// MatchWorkerLibrary 输入为实际监听路径/规则；只在目录注册阶段检查不应出现的jpg读取。
func (m *enrollmentMatcher) MatchWorkerLibrary(ctx context.Context, path string, _ []string, _ bool) (bool, error) {
	if m.initializing.Load() && strings.HasSuffix(strings.TrimSuffix(path, "/"), ".jpg") {
		return false, errors.New("ordinary file matched during directory enrollment")
	}
	return false, ctx.Err()
}

// TestDirectoryEnrollmentLeavesExistingPhotosAloneButObservesNewFiles 验证启动只注册目录，后续照片变化仍生产事件。
func TestDirectoryEnrollmentLeavesExistingPhotosAloneButObservesNewFiles(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "event")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "existing.jpg"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	matcher := &enrollmentMatcher{}
	matcher.initializing.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := make(chan ports.WorkerLibraryWatchChange, 16)
	watcher, err := (WorkerLibraryWatchFiles{Matcher: matcher}).WatchWorkerLibraryDirectories(ctx, root, []string{"excluded-pattern"}, "", true, func(ctx context.Context, change ports.WorkerLibraryWatchChange) error {
		select {
		case changes <- change:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	matcher.initializing.Store(false)
	created := filepath.Join(sub, "new.jpg")
	if err = os.WriteFile(created, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	for {
		select {
		case change := <-changes:
			for _, path := range change.Paths {
				if path == created {
					return
				}
			}
		case <-timer.C:
			t.Fatal("new photo event missing after directory-only enrollment")
		}
	}
}
