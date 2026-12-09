package application

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// memoryCancelStore 在阶段边界取消，未实现端口调用会直接暴露越界，不伪造 SQL/队列通过。
type memoryCancelStore struct {
	ports.WorkerMemoryGenerationStore
	stage            string
	cancel           context.CancelFunc
	mutex            sync.Mutex
	writes           int
	locked, unlocked bool
}

// stop 在 name 阶段触发当前任务取消；同批调用可能并行，因此取消是幂等的。
func (s *memoryCancelStore) stop(name string) {
	if name == s.stage {
		s.cancel()
	}
}

// WorkerMemoryOwners 返回一个合成用户，在读取后允许取消以验证锁外快照边界。
func (s *memoryCancelStore) WorkerMemoryOwners(context.Context) ([]string, error) {
	s.stop("owners")
	return []string{"fixture"}, nil
}

// WithWorkerMemoryGenerationLock 只记录锁生命周期并调用 callback，不模拟 PostgreSQL 锁。
func (s *memoryCancelStore) WithWorkerMemoryGenerationLock(_ context.Context, callback func() error) error {
	s.locked = true
	defer func() { s.unlocked = true }()
	s.stop("lock")
	return callback()
}

// ReadWorkerMemoryState 返回首次状态，并可在读取完成时取消；调用方不得继续生成或写进度。
func (s *memoryCancelStore) ReadWorkerMemoryState(context.Context) (json.RawMessage, error) {
	s.stop("state")
	return nil, nil
}

// SaveWorkerMemoryState 记录一次已完成的进度写入，取消不伪称撤回此写入。
func (s *memoryCancelStore) SaveWorkerMemoryState(context.Context, json.RawMessage) error {
	s.mutex.Lock()
	s.writes++
	s.mutex.Unlock()
	s.stop("save")
	return nil
}

// WorkerOnThisDayAssets 在筛选后取消；空候选不会启动记忆写入。
func (s *memoryCancelStore) WorkerOnThisDayAssets(context.Context, string, time.Time) ([]ports.WorkerMemoryYear, error) {
	s.stop("selection")
	if s.stage == "creation" {
		return []ports.WorkerMemoryYear{{Year: 2020, AssetIDs: []string{"fixture"}}}, nil
	}
	return nil, nil
}

// CreateWorkerMemory 在一个记忆完成后取消；已提交记忆不补偿，后续进度不能写入。
func (s *memoryCancelStore) CreateWorkerMemory(context.Context, string, domain.MemoryCreate) error {
	s.stop("creation")
	return nil
}

// WorkerBirthdayPeople 返回空人物列表，让测试只观察取消和进度边界。
func (s *memoryCancelStore) WorkerBirthdayPeople(context.Context, string, time.Time) ([]ports.WorkerMemoryBirthday, error) {
	return nil, nil
}

// TestWorkerMemoryCancellation 的 t 验证锁前/锁内、状态/筛选/进度完成后的取消不确认任务或继续写入。
func TestWorkerMemoryCancellation(t *testing.T) {
	for _, stage := range []string{"owners", "lock", "state", "selection", "creation", "save"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store := &memoryCancelStore{stage: stage, cancel: cancel}
			service := NewWorkerMemoryGenerate(store, func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC) }, nil)
			outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "MemoryGenerate"})
			if outcome != "" || !errors.Is(err, context.Canceled) {
				t.Fatalf("Cancellation lost: %q %v", outcome, err)
			}
			want := 0
			if stage == "save" {
				want = 1
			}
			if store.writes != want {
				t.Fatalf("Cancellation crossed progress boundary: %d", store.writes)
			}
			if store.locked != store.unlocked {
				t.Fatal("Lock released before handler completed")
			}
		})
	}
	service := NewWorkerMemoryGenerate(nil, nil, nil)
	for _, job := range []ports.QueuedJob{{Queue: "other", Name: "MemoryGenerate"}, {Queue: "backgroundTask", Name: "FileDelete"}} {
		if _, err := service.HandleWorkerJob(context.Background(), job); err == nil {
			t.Fatal("Unsupported memory job accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "MemoryGenerate"}); !errors.Is(err, context.Canceled) {
		t.Fatal("Early cancellation lost")
	}
}

// TestWorkerMemoryParallelDrain 的 t 验证首错之后仍等待另一条已启动链结束，防止锁外遗留写入。
func TestWorkerMemoryParallelDrain(t *testing.T) {
	started, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	failure := errors.New("memory fixture failure")
	go func() {
		finished <- workerMemoryParallel(context.Background(), 2, func(i int) error {
			if i == 0 {
				<-started
				return failure
			}
			close(started)
			<-release
			return nil
		})
	}()
	<-started
	select {
	case err := <-finished:
		t.Fatalf("Returned with work pending: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-finished:
		if !errors.Is(err, failure) {
			t.Fatalf("First error lost: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Parallel memory tasks did not drain")
	}
}

// TestWorkerMemoryCalendarClamp 的 t 核验年份替换对闰日夹到月末、UTC 日期不发生三月滚动。
func TestWorkerMemoryCalendarClamp(t *testing.T) {
	got := workerMemoryDate(time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC), 2023)
	if got.Format("2006-01-02") != "2023-02-28" {
		t.Fatalf("Invalid calendar clamp: %v", got)
	}
}
