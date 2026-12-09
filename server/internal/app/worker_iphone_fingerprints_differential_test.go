package app_test

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/app"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
	"os"
	"strconv"
	"testing"
	"time"
)

// workerIphoneRecordedJob 只记录真实持久进度；每次调用立即交给原BullMQ作业，不返回假数据或模拟成功。
type workerIphoneRecordedJob struct {
	job     *bullmq.Job
	History []ports.WorkerIphoneFingerprintProgress
}

// WorkerIphoneFingerprintData 返回原持久payload，不从case定义重新构造。
func (j *workerIphoneRecordedJob) WorkerIphoneFingerprintData() json.RawMessage { return j.job.Data }

// UpdateWorkerIphoneFingerprintProgress 先记录值快照，再真实写Redis；错误原样传播。
func (j *workerIphoneRecordedJob) UpdateWorkerIphoneFingerprintProgress(ctx context.Context, p ports.WorkerIphoneFingerprintProgress) error {
	j.History = append(j.History, p)
	return j.job.UpdateProgress(ctx, p)
}

// TestWorkerIphoneFingerprintsCase 在完整迁移库执行一个真实批次或整个消费生命周期，结果由Node独立回读。
func TestWorkerIphoneFingerprintsCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_IPHONE_FINGERPRINTS_TEST") != "isolated" {
		t.Skip("isolated fingerprint differential runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var ref struct {
		Cases []struct {
			Name, Mode, Role, Error string
			Concurrency             *string
			Limit                   int
			Stopped, Disabled       bool
		}
	}
	raw, err := os.ReadFile("/tmp/worker-iphone-fingerprints-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_IPHONE_FINGERPRINTS_CASE"))
	if err != nil || index < 0 || index >= len(ref.Cases) {
		t.Fatal("invalid fingerprint case")
	}
	f := ref.Cases[index]
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	backup := config.IphoneBackup{LibraryID: "60000000-0000-4000-8000-000000000001", Root: "/tmp/unimich-worker-iphone-fingerprints/files", Zone: "UTC"}
	if f.Disabled {
		backup = config.IphoneBackup{}
	}
	cfg := config.Config{RedisAddress: "127.0.0.1:6379", IphoneBackup: backup}
	result := map[string]any{}
	if f.Mode == "batch" {
		queue, e := jobqueue.NewWorkerIphoneFingerprintQueue(cfg.RedisAddress, "", "", 0)
		if e != nil {
			t.Fatal(e)
		}
		defer queue.Close()
		concurrency := 1
		if f.Concurrency != nil && *f.Concurrency == "2" {
			concurrency = 2
		}
		body, e := application.NewWorkerIphoneFingerprints(postgres.NewWorkerIphoneFingerprintStore(pool, backup), storage.WorkerIphoneFingerprintFiles{}, queue, backup.Library, concurrency)
		if e != nil {
			t.Fatal(e)
		}
		if f.Stopped {
			body.Stop()
		}
		observer, e := bullmq.NewQueue("fork-iphone-fingerprints", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Addr: cfg.RedisAddress, Prefix: "immich_bull"}), SkipMetasUpdate: true})
		if e != nil {
			t.Fatal(e)
		}
		defer observer.Close()
		job, e := observer.Job(ctx, backup.LibraryID)
		if e != nil || job == nil {
			t.Fatalf("missing real batch job: %v", e)
		}
		recorded := &workerIphoneRecordedJob{job: job, History: []ports.WorkerIphoneFingerprintProgress{}}
		progress, e := body.RunBatch(ctx, recorded)
		result["history"] = recorded.History
		result["return"] = nil
		result["error"] = ""
		if e != nil {
			result["error"] = e.Error()
		} else {
			result["return"] = progress
		}
	} else {
		runtime, e := app.NewWorkerIphoneFingerprintsRuntime(ctx, cfg, pool, f.Role, f.Concurrency)
		if e != nil {
			result["error"] = e.Error()
		} else {
			defer runtime.Close()
			result["error"] = ""
			if err = os.WriteFile("/tmp/unimich-worker-iphone-fingerprints/ready", []byte("ready"), 0600); err != nil {
				t.Fatal(err)
			}
			sequence := 0
			tick := time.NewTicker(20 * time.Millisecond)
			defer tick.Stop()
			for {
				if raw, e := os.ReadFile("/tmp/unimich-worker-iphone-fingerprints/request.json"); e == nil {
					var request struct {
						Sequence int
						Command  string
						Limit    int
					}
					if json.Unmarshal(raw, &request) == nil && request.Sequence > sequence {
						sequence = request.Sequence
						var value any
						var actionError error
						if request.Command == "progress" {
							value, actionError = runtime.Progress(ctx)
						} else {
							value, actionError = runtime.Command(ctx, request.Command, request.Limit)
						}
						message := ""
						if actionError != nil {
							message = actionError.Error()
						}
						reply, _ := json.Marshal(map[string]any{"sequence": sequence, "value": value, "error": message})
						if e = os.WriteFile("/tmp/unimich-worker-iphone-fingerprints/reply.json", reply, 0600); e != nil {
							t.Fatal(e)
						}
					}
				}
				if _, e = os.Stat("/tmp/unimich-worker-iphone-fingerprints/stop"); e == nil {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-tick.C:
				}
			}
			if e = runtime.Close(); e != nil {
				t.Fatal(e)
			}
		}
	}
	out, e := json.Marshal(result)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile("/tmp/worker-iphone-fingerprints-go.json", out, 0600); e != nil {
		t.Fatal(e)
	}
}
