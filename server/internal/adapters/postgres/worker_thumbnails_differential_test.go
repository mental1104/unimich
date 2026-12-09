package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// thumbnailBatchFault 只注入指定生产边界，真实SQL阶段及其他批次不被测试替身代写。
type thumbnailBatchFault struct {
	producer         *jobqueue.WorkerThumbnailsProducer
	batch, failBatch int
	failPeople       bool
}

// QueueWorkerThumbnails 对指定原批次返回传输失败，其他任务使用真实BullMQ选项和队列。
func (s *thumbnailBatchFault) QueueWorkerThumbnails(ctx context.Context, jobs []ports.WorkerThumbnailDispatch) error {
	s.batch++
	if s.batch == s.failBatch || (s.failPeople && len(jobs) > 0 && jobs[0].Name == ports.WorkerThumbnailPersonJob) {
		return errors.New("thumbnail fixture enqueue failure")
	}
	return s.producer.QueueWorkerThumbnails(ctx, jobs)
}

// TestWorkerThumbnailsQueueProtocolCase 在专属库执行一个原完整批量场景；Node另行读取人物引用、阶段和实际队列。
func TestWorkerThumbnailsQueueProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_THUMBNAILS_TEST") != "isolated" {
		t.Skip("isolated runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var ref struct {
		Now                 string
		UnsupportedPatterns []string
		Cases               []struct {
			Name, Outcome, Error string
			Data                 json.RawMessage
			FailBatch            int
			FailPeople           bool
		}
	}
	raw, err := os.ReadFile("/tmp/worker-thumbnails-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(workerThumbnailUnsupportedPatterns, ref.UnsupportedPatterns) {
		t.Fatal("Unsupported image suffixes drifted from original")
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_THUMBNAILS_CASE"))
	if err != nil || index < 0 || index >= len(ref.Cases) {
		t.Fatal("invalid thumbnail case")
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
	producer, err := jobqueue.NewWorkerThumbnailsProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	now, err := time.Parse(time.RFC3339Nano, ref.Now)
	if err != nil {
		t.Fatal(err)
	}
	handler := application.NewWorkerThumbnailsQueueAll(store, info, &thumbnailBatchFault{producer: producer, failBatch: f.FailBatch, failPeople: f.FailPeople}, func() time.Time { return now })
	outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "thumbnailGeneration", Name: "AssetGenerateThumbnailsQueueAll", Data: f.Data})
	message := ""
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			message = pg.Message
		} else {
			message = err.Error()
		}
	}
	if string(outcome) != f.Outcome || message != f.Error {
		t.Fatalf("Thumbnail queue %s outcome=%q error=%q want=%q %q", f.Name, outcome, message, f.Outcome, f.Error)
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("Thumbnail queue leaked pool resources")
	}
	t.Logf("Thumbnail queue %s matched original outcome", f.Name)
}
