package postgres

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/globmatch"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
)

// TestWorkerLibraryProtocolCase 仅在专属完整迁移容器执行一个真实业务；终态由独立Node进程读SQL/Redis/文件核对。
func TestWorkerLibraryProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_LIBRARY_TEST") != "isolated" {
		t.Skip("isolated library differential runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var ref struct {
		Now   string
		Cases []struct {
			Name, Job, Outcome, Error string
			Data                      json.RawMessage
			Backup                    bool
			Index, Publish, Manual    bool
		}
	}
	raw, err := os.ReadFile("/tmp/worker-library-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_LIBRARY_CASE"))
	if err != nil || index < 0 || index >= len(ref.Cases) {
		t.Fatal("invalid library case")
	}
	f := ref.Cases[index]
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewIdentityStore(pool)
	matcher, err := globmatch.NewWorkerLibraryMatcher()
	if err != nil {
		t.Fatal(err)
	}
	media, err := storage.NewMediaFiles("/tmp/unimich-worker-library/media", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer media.Close()
	jobs, err := jobqueue.NewWorkerLibraryProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	now, err := time.Parse(time.RFC3339Nano, ref.Now)
	if err != nil {
		t.Fatal(err)
	}
	backup := config.IphoneBackup{}
	if f.Backup {
		backup = config.IphoneBackup{LibraryID: "60000000-0000-4000-8000-000000000001", Root: "/tmp/unimich-worker-library/external", Zone: "UTC"}
	}
	handler := application.NewWorkerLibrary(store, storage.NewWorkerLibraryFiles(media, matcher), matcher, jobs, application.NewWorkerLibraryAssetEvents(store, jobs), ports.WorkerLibraryOptions{ContentHashIndex: f.Index, ContentHashPublish: f.Publish, ManualScanOnly: f.Manual}, backup.Library, func() time.Time { return now })
	handler.SetWorkerLibraryDirectoryRoots([]string{"/tmp/unimich-worker-library/external"})
	outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Name: f.Job, Queue: "library", Data: f.Data})
	if string(outcome) != f.Outcome || (err != nil) != (f.Error != "") {
		t.Fatalf("%s outcome=%q error=%v want=%q %q", f.Name, outcome, err, f.Outcome, f.Error)
	}
}
