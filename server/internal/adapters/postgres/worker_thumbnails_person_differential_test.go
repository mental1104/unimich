package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/adapters/workerthumbnails"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestWorkerPersonThumbnailProtocolCase 执行真实人物SQL/解码/裁剪/编码，Node独立比较文件字节/ICC/关系和原片未变。
// 媒体底层错误按发生与否比较，PG异常精确比较原message，不把不同原生工具包装文本声称为协议一致。
func TestWorkerPersonThumbnailProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_THUMBNAILS_PERSON_TEST") != "isolated" {
		t.Skip("isolated person thumbnail runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var ref struct {
		ExiftoolPath string
		Cases        []struct {
			Name, Outcome, Error string
			FailUpdate           bool
		}
	}
	raw, err := os.ReadFile("/tmp/worker-thumbnails-person-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_THUMBNAILS_PERSON_CASE"))
	if err != nil || index < 0 || index >= len(ref.Cases) {
		t.Fatal("invalid person thumbnail case")
	}
	f := ref.Cases[index]
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewIdentityStore(pool)
	info, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	root := "/tmp/unimich-worker-person-thumbnail-fixture"
	renderer, err := workerthumbnails.NewRenderer("/tmp/unimich-profile-image", ref.ExiftoolPath, root+"/scratch")
	if err != nil {
		t.Fatal(err)
	}
	paths, err := storage.NewWorkerMediaPaths(root + "/media")
	if err != nil {
		t.Fatal(err)
	}
	handler := application.NewWorkerPersonThumbnail(store, info, renderer, paths, storage.WorkerFileMigrationFiles{}, false)
	outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Name: "PersonGenerateThumbnail", Queue: "thumbnailGeneration", Data: json.RawMessage(`{"ownerId":"20000000-0000-4000-8000-000000000001","personGroupId":"90000000-0000-4000-8000-000000000001"}`)})
	if string(outcome) != f.Outcome || (err != nil) != (f.Error != "") {
		t.Fatalf("Person thumbnail %s outcome=%q error=%v want=%q %q", f.Name, outcome, err, f.Outcome, f.Error)
	}
	if f.FailUpdate {
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Message != f.Error {
			t.Fatalf("Person SQL failure mismatch: %v", err)
		}
	}
	entries, err := os.ReadDir(root + "/scratch")
	if err != nil || len(entries) != 0 {
		t.Fatalf("Person temporary files leaked: %v %v", entries, err)
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("Person thumbnail leaked database connection")
	}
	t.Logf("Person thumbnail %s matched original outcome and resource lifecycle", f.Name)
}
