package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/geodata"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/metadata"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
)

// TestWorkerMetadataCompositionDifferential 仅在专属容器组装完整原生主体；全部重分支是实际适配，不注入空事件或假工具。
// t接收构造/输入错误；两次重入的业务结果交给独立Node回读SQL、文件、队列和消息，不以返回值替代验收。
func TestWorkerMetadataCompositionDifferential(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_METADATA_COMPOSITION_TEST") != "isolated" {
		t.Skip("isolated metadata composition runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var input struct {
		Root, Binary, IndexPath, DataPath, BuildFolder, Library, UploadRoot, Historical string
		TimelineEnabled, ReferencesEnabled, TemplateEnabled, EncodeEnabled              bool
		Data                                                                            json.RawMessage
		Steps                                                                           int
	}
	raw, err := os.ReadFile("/tmp/worker-metadata-composition-input.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewIdentityStore(pool)
	media := NewWorkerMediaStore(pool, config.IphoneBackup{})
	files, err := storage.NewMediaFiles(input.Root, media)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := storage.NewWorkerMediaPaths(input.Root)
	if err != nil {
		t.Fatal(err)
	}
	exif, err := metadata.NewWorkerMetadataExif(input.Binary)
	if err != nil {
		t.Fatal(err)
	}
	geo, err := metadata.NewWorkerMetadataGeoTZ(input.IndexPath, input.DataPath)
	if err != nil {
		t.Fatal(err)
	}
	reader := metadata.NewWorkerMetadataReader(exif, metadata.NewWorkerMetadataProbe("/usr/bin/ffprobe"), geo)
	policy, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{MachineLearningEnabled: true, MachineLearningURL: "http://127.0.0.1:3003"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	metadataJobs, err := jobqueue.NewMetadata("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer metadataJobs.Close()
	thumbnailJobs, err := jobqueue.NewWorkerThumbnailsProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer thumbnailJobs.Close()
	motionJobs, err := jobqueue.NewWorkerMetadataMotionProducer("127.0.0.1:6379", "", "", 0, input.EncodeEnabled)
	if err != nil {
		t.Fatal(err)
	}
	defer motionJobs.Close()
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	timelineJobs, err := jobqueue.NewTimelineDates(ctx, "127.0.0.1:6379", "", "", 0, client, input.TimelineEnabled)
	if err != nil {
		t.Fatal(err)
	}
	defer timelineJobs.Close()
	timeline := application.NewTimelineDates(ctx, media, timelineJobs)
	defer timeline.Close()
	eventJobs, err := jobqueue.NewWorkerMetadataEventProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer eventJobs.Close()
	referenceJobs, err := jobqueue.NewWorkerMetadataReferenceProducer("127.0.0.1:6379", "", "", 0, input.ReferencesEnabled)
	if err != nil {
		t.Fatal(err)
	}
	defer referenceJobs.Close()
	references, err := application.NewWorkerMetadataIphoneEvents(store, referenceJobs, input.ReferencesEnabled, input.Library, input.UploadRoot, input.Historical)
	if err != nil {
		t.Fatal(err)
	}
	defer references.Close()
	bus, err := events.NewConfigBus("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	workflowJobs, err := jobqueue.NewWorkerOCRProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer workflowJobs.Close()
	workflow := application.NewWorkerOCRWorkflowEvents(store, workflowJobs)
	notifications := application.NewWorkerMetadataNotifications(store, bus)
	completedEvents, err := application.NewWorkerMetadataEvents(store, eventJobs, timeline, references, notifications, workflow, input.TemplateEnabled)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Now
	var sequence atomic.Int64
	sequence.Store(1000)
	// uuid只固定本轮随机源；原人物与motion共享递增序列，数据库/文件/队列均是真实实现。
	uuid := func() (string, error) { return fmt.Sprintf("40000000-0000-4000-8000-%012d", sequence.Add(1)), nil }
	var single *application.WorkerMetadata
	// extract对新motion递归调用同一原生主体；原未分类VIDEO重投路径也必须实际执行。
	extract := func(ctx context.Context, id string) error {
		payload, _ := json.Marshal(map[string]any{"id": id})
		_, err := single.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "metadataExtraction", Name: "AssetExtractMetadata", Data: payload})
		return err
	}
	motion := application.NewWorkerMetadataMotion(store, storage.WorkerMetadataMotionFiles{}, exif, paths, motionJobs, extract, uuid, clock)
	single = application.NewWorkerMetadata(application.WorkerMetadataDependencies{Store: store, Config: policy, Reader: reader, Files: files, Tags: media, Geocoder: application.NewGeodata(media, geodata.NewCountryNames(input.BuildFolder)), Jobs: metadataJobs, Faces: application.NewWorkerMetadataFaces(store, thumbnailJobs, uuid), Motion: motion, Live: application.NewWorkerMetadataLive(store, bus), Events: completedEvents, Clock: clock})
	results := []map[string]any{}
	if input.Steps == 0 {
		input.Steps = 2
	}
	for n := 0; n < input.Steps; n++ {
		outcome, err := single.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "metadataExtraction", Name: "AssetExtractMetadata", Data: input.Data})
		completedEvents.WaitForDiscovery()
		result := map[string]any{"outcome": string(outcome), "error": "", "uuids": sequence.Load() - 1000}
		result["sqlState"] = ""
		if err != nil {
			result["error"] = err.Error()
			var serverError *pgconn.PgError
			if errors.As(err, &serverError) {
				result["sqlState"] = serverError.Code
			}
		}
		results = append(results, result)
	}
	raw, err = json.Marshal(results)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("/tmp/worker-metadata-composition-result.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
}
