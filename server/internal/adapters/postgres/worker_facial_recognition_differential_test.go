package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"strconv"
	"testing"
	"time"
)

// recognitionProducerFault 只注入原明确生产边界失败；其他等待/入队使用真实BullMQ。
type recognitionProducerFault struct {
	*jobqueue.WorkerFacialRecognitionProducer
	batch, failBatch int
	failThumbnail    bool
}

// QueueWorkerRecognitionBatch 在指定批次返回传输故障，保留已成功入队的其他批次。
func (s *recognitionProducerFault) QueueWorkerRecognitionBatch(ctx context.Context, ids []string) error {
	s.batch++
	if s.batch == s.failBatch {
		return errors.New("recognition fixture batch failure")
	}
	return s.WorkerFacialRecognitionProducer.QueueWorkerRecognitionBatch(ctx, ids)
}

// QueueWorkerRecognitionThumbnail 注入发生在person已独立提交后的生产失败，不直接改写数据库结果。
func (s *recognitionProducerFault) QueueWorkerRecognitionThumbnail(ctx context.Context, owner, group string) error {
	if s.failThumbnail {
		return errors.New("recognition fixture thumbnail failure")
	}
	return s.WorkerFacialRecognitionProducer.QueueWorkerRecognitionThumbnail(ctx, owner, group)
}

// TestWorkerFacialRecognitionProtocolCase 在专属向量库执行原方法的一例，独立Node再核验组/人物/派发和900锁释放。
func TestWorkerFacialRecognitionProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_FACIAL_RECOGNITION_TEST") != "isolated" {
		t.Skip("isolated runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var ref struct {
		Now   string
		Cases []struct {
			Name, Job, Outcome, Error string
			Data                      json.RawMessage
			FailBatch                 int
			FailThumbnail             bool
		}
	}
	raw, err := os.ReadFile("/tmp/worker-facial-recognition-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_FACIAL_RECOGNITION_CASE"))
	if err != nil || index < 0 || index >= len(ref.Cases) {
		t.Fatal("invalid facial recognition case")
	}
	f := ref.Cases[index]
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store, err := NewWorkerFacialRecognitionStore(pool, "vchord", func() int { return 3 })
	if err != nil {
		t.Fatal(err)
	}
	info, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{MachineLearningEnabled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := jobqueue.NewWorkerFacialRecognitionProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	files, err := storage.NewWorkerPersonFiles("/tmp/worker-recognition-person-files")
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	now, err := time.Parse(time.RFC3339Nano, ref.Now)
	if err != nil {
		t.Fatal(err)
	}
	handler := application.NewWorkerFacialRecognition(store, info, &recognitionProducerFault{WorkerFacialRecognitionProducer: producer, failBatch: f.FailBatch, failThumbnail: f.FailThumbnail}, application.NewPersonCleanup(store, files), func() time.Time { return now })
	outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "facialRecognition", Name: f.Job, Data: f.Data})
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
		t.Fatalf("Recognition %s outcome=%q error=%q want=%q %q", f.Name, outcome, message, f.Outcome, f.Error)
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("Recognition leaked pool resources")
	}
	t.Logf("Facial recognition %s matched original outcome", f.Name)
}
