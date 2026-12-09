package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/adapters/workerthumbnails"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// TestWorkerAssetThumbnailProtocolCase 在完整原迁移专属库执行一次实际业务，Node另行核验文件、SQL、队列及恢复清理。
func TestWorkerAssetThumbnailProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_THUMBNAILS_ASSET_TEST") != "isolated" {
		t.Skip("isolated asset thumbnail runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var ref struct {
		ExiftoolPath, FfmpegPath string
		VideoPolicies            []struct {
			Video   ports.WorkerThumbnailVideo
			Size    int
			Tonemap string
			Args    []string
		}
		Cases []struct {
			Name, Job, Outcome, Error string
			DatabaseError             bool
		}
	}
	raw, err := os.ReadFile("/tmp/worker-thumbnails-asset-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_THUMBNAILS_ASSET_CASE"))
	if err != nil || index < 0 || index >= len(ref.Cases) {
		t.Fatal("invalid asset thumbnail case")
	}
	f := ref.Cases[index]
	if index == 0 {
		for _, policy := range ref.VideoPolicies {
			args := workerthumbnails.WorkerThumbnailVideoArguments("synthetic-source", "synthetic-target", policy.Video, policy.Size, policy.Tonemap)
			if !reflect.DeepEqual(args, policy.Args) {
				t.Fatalf("ffmpeg thumbnail policy differs: actual=%q want=%q", args, policy.Args)
			}
		}
		t.Logf("original ffmpeg thumbnail policies matched: %d (HDR cases compare command only)", len(ref.VideoPolicies))
	}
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
	root := "/tmp/unimich-worker-asset-thumbnail-fixture"
	renderer, err := workerthumbnails.NewRenderer("/tmp/unimich-profile-image", ref.ExiftoolPath, root+"/scratch")
	if err != nil {
		t.Fatal(err)
	}
	video, err := workerthumbnails.NewVideoRenderer(ref.FfmpegPath)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := storage.NewWorkerMediaPaths(root + "/media")
	if err != nil {
		t.Fatal(err)
	}
	files, err := storage.NewMediaFiles(root+"/media", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	jobs, err := jobqueue.NewBackground("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	handler := application.NewWorkerAssetThumbnails(store, info, info, renderer, video, paths, storage.WorkerFileMigrationFiles{}, files, jobs, false)
	queue := "thumbnailGeneration"
	if f.Job == "AssetEditThumbnailGeneration" {
		queue = "editor"
	}
	outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Name: f.Job, Queue: queue, Data: json.RawMessage(`{"id":"50000000-0000-4000-8000-000000000001"}`)})
	if string(outcome) != f.Outcome || (err != nil) != (f.Error != "") {
		t.Fatalf("%s outcome=%q error=%v want=%q %q", f.Name, outcome, err, f.Outcome, f.Error)
	}
	if f.DatabaseError {
		var pgerr *pgconn.PgError
		if !errors.As(err, &pgerr) || pgerr.Message != f.Error {
			t.Fatalf("%s database error=%v want=%q", f.Name, err, f.Error)
		}
	}
	t.Logf("real asset thumbnail case %d %s outcome=%q error=%v", index, f.Name, outcome, err)
}
