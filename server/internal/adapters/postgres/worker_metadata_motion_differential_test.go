package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/metadata"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// workerMetadataMotionConfig 仅固定隔离测试的配置输入，递归提取仍调用真正原生主体及SQL/队列。
type workerMetadataMotionConfig struct{}

// WorkerMetadataPolicy 在ctx下返回显式合成配置，不进行外部读取或启用新功能。
func (workerMetadataMotionConfig) WorkerMetadataPolicy(ctx context.Context, cached bool) (ports.WorkerMetadataPolicy, error) {
	return ports.WorkerMetadataPolicy{}, ctx.Err()
}

// workerMetadataMotionBoundary 将同一生产/隐藏事件边界故障施加到真实适配，保留已提交数据库与文件。
type workerMetadataMotionBoundary struct {
	metadata       *jobqueue.Metadata
	motion         *jobqueue.WorkerMetadataMotionProducer
	failQueue, url string
	failEvents     bool
}

// QueueWorkerMetadataExtraction 在ctx下委托真实稳定ID恢复，只对指定边界注入与Node相同错误。
func (p *workerMetadataMotionBoundary) QueueWorkerMetadataExtraction(ctx context.Context, id string, data json.RawMessage, kind string) error {
	if p.failQueue == "metadataExtraction" {
		return errors.New("synthetic metadata motion queue failure")
	}
	return p.metadata.QueueWorkerMetadataExtraction(ctx, id, data, kind)
}

// QueueWorkerMotionDelete 在ctx下保持deleteOnDisk明确真假，指定故障不会执行真实删除或清队列。
func (p *workerMetadataMotionBoundary) QueueWorkerMotionDelete(ctx context.Context, id string, flag *bool) error {
	if p.failQueue == "backgroundTask" {
		return errors.New("synthetic metadata motion queue failure")
	}
	return p.motion.QueueWorkerMotionDelete(ctx, id, flag)
}

// QueueWorkerMetadataMotionEncode 在ctx下真实addBulk编码任务，指定故障供账本失败语义对照。
func (p *workerMetadataMotionBoundary) QueueWorkerMetadataMotionEncode(ctx context.Context, id string) error {
	if p.failQueue == "videoConversion" {
		return errors.New("synthetic metadata motion queue failure")
	}
	return p.motion.QueueWorkerMetadataMotionEncode(ctx, id)
}

// AssetHidden 在ctx下通过本轮loopback HTTP接收器发送原隐藏事件边界，不读取真实用户或外部地址。
func (p *workerMetadataMotionBoundary) AssetHidden(ctx context.Context, owner, id string) error {
	if p.failEvents {
		return errors.New("synthetic metadata hidden event failure")
	}
	raw, e := json.Marshal(map[string]any{"event": "on_asset_hidden", "owner": owner, "data": id})
	if e != nil {
		return e
	}
	request, e := http.NewRequestWithContext(ctx, http.MethodPost, p.url, bytes.NewReader(raw))
	if e != nil {
		return e
	}
	response, e := http.DefaultClient.Do(request)
	if e != nil {
		return e
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return errors.New("synthetic hidden receiver rejected event")
	}
	return nil
}

// TestWorkerMetadataMotionDifferential 执行完整原生motion或LivePhoto分支，实际状态由独立Node客户端比较；不注册消费者。
func TestWorkerMetadataMotionDifferential(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_METADATA_MOTION_TEST") != "isolated" {
		t.Skip("isolated metadata motion runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var input struct {
		Race                               bool
		VideoSourcePath                    string
		EncodeEnabled                      bool
		Mode, Root, Binary, FailQueue, URL string
		UUIDStart                          int
		FailEvents                         bool
		Asset                              ports.WorkerMetadataAsset
		Tags                               map[string]any
		Dates                              ports.WorkerMetadataDates
		Stats                              ports.WorkerMetadataFileStat
	}
	raw, e := os.ReadFile("/tmp/worker-metadata-motion-input.json")
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, &input); e != nil {
		t.Fatal(e)
	}
	pool, e := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	store := NewIdentityStore(pool)
	producer, e := jobqueue.NewMetadata("127.0.0.1:6379", "", "", 0)
	if e != nil {
		t.Fatal(e)
	}
	defer producer.Close()
	motionJobs, e := jobqueue.NewWorkerMetadataMotionProducer("127.0.0.1:6379", "", "", 0, input.EncodeEnabled)
	if e != nil {
		t.Fatal(e)
	}
	defer motionJobs.Close()
	boundary := &workerMetadataMotionBoundary{metadata: producer, motion: motionJobs, failQueue: input.FailQueue, url: input.URL, failEvents: input.FailEvents}
	clock := func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 123000000, time.UTC) }
	sequence := input.UUIDStart
	if sequence == 0 {
		sequence = 1000
	}
	start := sequence
	var outcomeError error
	if input.Mode == "live" {
		cid, _ := input.Tags["ContentIdentifier"].(string)
		outcomeError = application.NewWorkerMetadataLive(store, boundary).LinkWorkerMetadataLive(ctx, input.Asset, cid)
	} else {
		paths, e := storage.NewWorkerMediaPaths(input.Root)
		if e != nil {
			t.Fatal(e)
		}
		exif, e := metadata.NewWorkerMetadataExif(input.Binary)
		if e != nil {
			t.Fatal(e)
		}
		handler := application.NewWorkerMetadata(application.WorkerMetadataDependencies{Store: store, Config: workerMetadataMotionConfig{}, Jobs: boundary, Clock: clock})
		extract := func(ctx context.Context, id string) error {
			payload, _ := json.Marshal(map[string]any{"id": id})
			_, e := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "metadataExtraction", Name: "AssetExtractMetadata", Data: payload})
			return e
		}
		uuid := func() (string, error) { sequence++; return fmt.Sprintf("40000000-0000-4000-8000-%012d", sequence), nil }
		var motionStore ports.WorkerMetadataMotionStore = store
		if input.Race {
			motionStore = &workerMetadataMotionRace{IdentityStore: store, pool: pool, root: input.Root, videoPath: input.VideoSourcePath}
		}
		motion := application.NewWorkerMetadataMotion(motionStore, storage.WorkerMetadataMotionFiles{}, exif, paths, boundary, extract, uuid, clock)
		outcomeError = motion.ApplyWorkerMetadataMotion(ctx, input.Asset, input.Tags, input.Dates, input.Stats)
	}
	result := struct {
		Error string
		UUIDs int
	}{UUIDs: sequence - start}
	if outcomeError != nil {
		result.Error = outcomeError.Error()
	}
	encoded, e := json.Marshal(result)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile("/tmp/worker-metadata-motion-result.json", encoded, 0600); e != nil {
		t.Fatal(e)
	}
}

// WorkerMetadataMotionEncodeEnabled 保留原角色停用输入，不能为了测试编码而默认启用该队列。
func (p *workerMetadataMotionBoundary) WorkerMetadataMotionEncodeEnabled() bool {
	return p.motion.WorkerMetadataMotionEncodeEnabled()
}

// workerMetadataMotionRace 在初次查重后用另一真实连接提交竞争资产，再调用原插入触发实际唯一键冲突。
type workerMetadataMotionRace struct {
	*IdentityStore
	pool            *pgxpool.Pool
	root, videoPath string
}

// CreateWorkerMetadataMotion 只固定隔离测试的竞争时刻；查重、原insert错误分类和恢复仍执行真实生产适配。
func (p *workerMetadataMotionRace) CreateWorkerMetadataMotion(ctx context.Context, input ports.WorkerMetadataMotionCreate) (ports.WorkerMetadataMotionAsset, error) {
	path := strings.TrimSuffix(p.root, "/derived") + "/race.mp4"
	_, e := p.pool.Exec(ctx, `INSERT INTO asset(id,"ownerId","libraryId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm",visibility)VALUES('40000000-0000-4000-8000-000000002000',$1,$2,'VIDEO',$3,'race.mp4',$4,$5,$6,$7,'sha1','timeline')`, input.OwnerID, input.LibraryID, path, input.Dates.DateTimeOriginal, input.ModifiedAt, input.Dates.LocalDateTime, input.Checksum)
	if e != nil {
		return ports.WorkerMetadataMotionAsset{}, e
	}
	video, e := os.ReadFile(p.videoPath)
	if e != nil {
		return ports.WorkerMetadataMotionAsset{}, e
	}
	if e = os.WriteFile(path, video, 0666); e != nil {
		return ports.WorkerMetadataMotionAsset{}, e
	}
	return p.IdentityStore.CreateWorkerMetadataMotion(ctx, input)
}
