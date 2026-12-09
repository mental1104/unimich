package storage_test

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/adapters/globmatch"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWorkerLibraryWatchProtocol 在隔离容器实际接收inode变化并写真实Redis；Node独立操纵合成目录和核对journal/队列。
func TestWorkerLibraryWatchProtocol(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_LIBRARY_TEST") != "isolated" {
		t.Skip("isolated library watcher runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	root := "/tmp/unimich-worker-library-watch"
	mode := os.Getenv("UNIMICH_WORKER_LIBRARY_WATCH_CASE")
	matcher, err := globmatch.NewWorkerLibraryMatcher()
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := jobqueue.NewWorkerLibraryProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	factory := storage.WorkerLibraryWatchFiles{Matcher: matcher}
	var watch ports.WorkerLibraryWatcher
	// submit 保留原目录增量payload，暂停队列仍进行真实生产。
	attempts := 0
	submit := func(ctx context.Context, change ports.WorkerLibraryWatchChange) error {
		attempts++
		if mode == "retry" && attempts == 1 {
			failed, e := jobqueue.NewWorkerLibraryProducer("127.0.0.1:6379", "", "", 0)
			if e != nil {
				return e
			}
			failed.Close()
			e = failed.QueueWorkerLibrary(ctx, []ports.WorkerLibraryDispatch{{Name: "LibraryScanQueueAll"}})
			os.WriteFile(root+"/failed", []byte("failed"), 0600)
			return e
		}
		if mode == "retry" {
			for {
				if _, e := os.Stat(root + "/recover"); e == nil {
					break
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(20 * time.Millisecond):
				}
			}
		}
		return jobs.QueueWorkerLibrary(ctx, []ports.WorkerLibraryDispatch{{Name: "LibrarySyncFiles", Data: ports.WorkerLibraryJob{LibraryID: "60000000-0000-4000-8000-000000000001", Paths: change.Paths, DirectoryWatch: &ports.WorkerLibraryDirectoryScope{Root: root + "/root", Directories: change.Directories}}}})
	}
	if mode == "ordinary" {
		watch, err = factory.WatchWorkerLibrary(ctx, ports.WorkerLibrary{ID: "60000000-0000-4000-8000-000000000001", ImportPaths: []string{root + "/root"}, ExclusionPatterns: []string{"**/skip.*"}}, func(ctx context.Context, path string, deleted bool) error {
			name := "LibrarySyncFiles"
			if deleted {
				name = "LibraryRemoveAsset"
			}
			return jobs.QueueWorkerLibrary(ctx, []ports.WorkerLibraryDispatch{{Name: name, Data: ports.WorkerLibraryJob{LibraryID: "60000000-0000-4000-8000-000000000001", Paths: []string{path}}}})
		})
	} else {
		watch, err = factory.WatchWorkerLibraryDirectories(ctx, root+"/root", []string{"**/skip.*"}, root+"/state/pending.json", true, submit)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if err = os.WriteFile(root+"/ready", []byte("ready"), 0600); err != nil {
		t.Fatal(err)
	}
	// waitSignal 只用于隔离测试进程协调，不属于生产watcher轮询。
	waitSignal := func(name string) {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			if _, err := os.Stat(filepath.Join(root, name)); err == nil {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-ticker.C:
			}
		}
	}
	waitSignal("stop")
	if err = watch.Close(); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]bool{"closed": true})
	if err = os.WriteFile(root+"/closed", raw, 0600); err != nil {
		t.Fatal(err)
	}
	waitSignal("finish")
}
