package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/adapters/workerworkflow"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/mental1104/immich/server/internal/transport/httpapi"
	"github.com/mental1104/immich/server/internal/transport/socketio"
)

// TestWorkerWorkflowDifferential 执行真实 PG/Extism WASM/应用/队列链；结果由隔离 Node 独立回读比较。
func TestWorkerWorkflowDifferential(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_WORKFLOW_TEST") != "isolated" {
		t.Skip("isolated workflow runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var input struct {
		Data                         json.RawMessage
		Steps                        int
		Root                         string
		Mode                         string
		Manifest                     json.RawMessage
		Core, External               string
		Development, ExternalAllowed bool
	}
	raw, err := os.ReadFile("/tmp/worker-workflow-input.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	if input.Mode == "manifest" {
		out, err := application.ParseWorkerWorkflowManifest(input.Manifest)
		result := map[string]any{"valid": err == nil}
		if err == nil {
			result["data"] = out
		}
		bytes, _ := json.Marshal(result)
		if err = os.WriteFile("/tmp/worker-workflow-go.json", bytes, 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewIdentityStore(pool)
	media := NewWorkerMediaStore(pool, config.IphoneBackup{})
	background, err := jobqueue.NewBackground("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer background.Close()
	manual, err := jobqueue.NewManualJobs("127.0.0.1:6379", "", "", 0, background)
	if err != nil {
		t.Fatal(err)
	}
	defer manual.Close()
	sidecar, err := jobqueue.NewSidecar("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer sidecar.Close()
	sockets, err := socketio.New(ctx, "127.0.0.1:6379", "", "", 0, func(context.Context, *http.Request) (domain.Actor, error) {
		return domain.Actor{}, errors.New("synthetic workflow denies socket authentication")
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sockets.Close()
	read := application.NewAssetRead(media, nil, media)
	update := application.NewAssetUpdate(media, sidecar, read, input.Root, sockets, manual)
	ocr, err := jobqueue.NewWorkerOCRProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer ocr.Close()
	workflows := application.NewWorkerOCRWorkflowEvents(store, ocr)
	albums := application.NewAlbums(NewAlbumStore(pool), media, sockets, jobqueue.NewWorkerWorkflowNotifications(manual))
	tags := application.NewTags(media, media, sidecar, workflows)
	hosts := httpapi.NewWorkerWorkflowHosts(albums, tags, nil)
	runtime, err := workerworkflow.NewWorkerWorkflowRuntime(hosts, time.Now, func(text string) { t.Log(text) })
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close(ctx)
	sequence := 1000
	worker := application.NewWorkerWorkflow(store, runtime, application.NewWorkerWorkflowAssets(update), func() (string, error) { sequence++; return fmt.Sprintf("40000000-0000-4000-8000-%012d", sequence), nil })
	syncFailures := 0
	if input.Mode == "sync" {
		importer := application.NewWorkerWorkflowImport(store, storage.WorkerWorkflowFiles{})
		syncFailures = len(importer.Sync(ctx, input.Core, input.External, input.Development, input.ExternalAllowed))
	}
	var loadErrors []error
	if input.Mode != "sync" {
		loadErrors = worker.LoadWorkerWorkflowPlugins(ctx)
	}
	results := []map[string]any{}
	for range input.Steps {
		outcome, err := worker.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "workflow", Name: "WorkflowAssetTrigger", Data: input.Data})
		row := map[string]any{"outcome": string(outcome), "error": nil}
		if err != nil {
			row["error"] = err.Error()
		}
		results = append(results, row)
	}
	bytes, err := json.Marshal(map[string]any{"results": results, "loadErrors": len(loadErrors), "syncFailures": syncFailures})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("/tmp/worker-workflow-go.json", bytes, 0600); err != nil {
		t.Fatal(err)
	}
}
