package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/machinelearning"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"strconv"
	"testing"
	"time"
)

// faceDetectionProducerFault 只对原检测批次注入传输错误；其他检测/识别/清理生产均使用真实 BullMQ。
type faceDetectionProducerFault struct {
	*jobqueue.WorkerFaceDetectionProducer
	batch, fail int
}

// QueueWorkerFaceDetection 记录当前批次，故障让真实业务执行失败账本，而非直接改库构造终态。
func (s *faceDetectionProducerFault) QueueWorkerFaceDetection(ctx context.Context, ids []string) error {
	s.batch++
	if s.batch == s.fail {
		return errors.New("face fixture enqueue failure")
	}
	return s.WorkerFaceDetectionProducer.QueueWorkerFaceDetection(ctx, ids)
}

// TestWorkerFaceDetectionProtocolCase 在专属库执行原方法保存的一例，Node 另行验证持久化和实际 HTTP 请求。
func TestWorkerFaceDetectionProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_FACE_DETECTION_TEST") != "isolated" {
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
		}
	}
	raw, err := os.ReadFile("/tmp/worker-face-detection-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_FACE_DETECTION_CASE"))
	if err != nil || index < 0 || index >= len(ref.Cases) {
		t.Fatal("invalid face detection case")
	}
	f := ref.Cases[index]
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewIdentityStore(pool)
	info, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{MachineLearningEnabled: true, MachineLearningURL: "http://immich-machine-learning:3003"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := jobqueue.NewWorkerFaceDetectionProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	encoder := machinelearning.NewTextEncoder(ctx, nil)
	defer encoder.Close()
	if err = encoder.Configure(domain.MachineLearningEndpoints{Enabled: true, URLs: []string{"http://127.0.0.1:19032/"}}); err != nil {
		t.Fatal(err)
	}
	files, err := storage.NewWorkerPersonFiles("/tmp/worker-face-person-files")
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	cleanup := application.NewPersonCleanup(store, files)
	now, err := time.Parse(time.RFC3339Nano, ref.Now)
	if err != nil {
		t.Fatal(err)
	}
	uuid := 0
	handler := application.NewWorkerFaceDetection(store, info, &faceDetectionProducerFault{WorkerFaceDetectionProducer: producer, fail: f.FailBatch}, encoder, cleanup, func() time.Time { return now }, func() (string, error) { uuid++; return fmt.Sprintf("80000000-0000-4000-8000-%012d", uuid), nil })
	outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "faceDetection", Name: f.Job, Data: f.Data})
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
		t.Fatalf("Face detection %s outcome=%q error=%q want=%q %q", f.Name, outcome, message, f.Outcome, f.Error)
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("Face detection leaked pool resources")
	}
	t.Logf("Face detection %s matched original outcome", f.Name)
}
