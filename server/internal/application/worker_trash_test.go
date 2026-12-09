package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"iter"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// workerTrashBoundary 记录配置、迭代关闭和批次，注入读取/入队故障及取消以核验任务编排。
type workerTrashBoundary struct {
	count, failRow, failBatch, reads, streams int
	batches                                   []int
	closed                                    bool
	selection                                 ports.WorkerTrashSelection
	configErr, errorValue                     error
	cancel                                    context.CancelFunc
}

// WorkerTrashPolicy 返回固定合成策略，统计每次读取并按 configErr 保留配置故障身份。
func (s *workerTrashBoundary) WorkerTrashPolicy(context.Context) (ports.WorkerTrashPolicy, error) {
	s.reads++
	return ports.WorkerTrashPolicy{Enabled: true, Days: 30}, s.configErr
}

// WorkerTrashAssets 记录 selection，并在 yield 结束或失败时标记资源关闭，不模拟数据库状态。
// ctx 由应用负责检查；此端口故意继续提供 ID，才能发现应用取消处理缺失。
func (s *workerTrashBoundary) WorkerTrashAssets(_ context.Context, selection ports.WorkerTrashSelection) iter.Seq2[string, error] {
	s.streams++
	s.selection = selection
	return func(yield func(string, error) bool) {
		defer func() { s.closed = true }()
		for index := 0; index < s.count; index++ {
			if index == s.failRow {
				yield("", s.errorValue)
				return
			}
			if !yield(strconv.Itoa(index), nil) {
				return
			}
		}
	}
}

// QueueWorkerAssetDeletes 记录 ids 的实际批长；指定失败批返回错误，cancel 用于模拟入队后收到退出信号。
func (s *workerTrashBoundary) QueueWorkerAssetDeletes(_ context.Context, ids []string) error {
	s.batches = append(s.batches, len(ids))
	if len(s.batches) == s.failBatch {
		return s.errorValue
	}
	if s.cancel != nil {
		s.cancel()
	}
	return nil
}

// TestWorkerTrashFailureBoundaries 验证半批读取失败、批量入队失败和取消都会关闭迭代，不继续生成后续任务。
// t 的端口夹具只检查失败编排；SQL 筛选及真实 Redis 内容由独立 Node 协议测试覆盖。
func TestWorkerTrashFailureBoundaries(t *testing.T) {
	failure := errors.New("trash boundary failure")
	for _, fixture := range []struct {
		name       string
		row, batch int
		want       []int
	}{{"stream-half-batch", 1001, -1, []int{1000}}, {"second-batch", -1, 2, []int{1000, 1000}}} {
		t.Run(fixture.name, func(t *testing.T) {
			state := &workerTrashBoundary{count: 2500, failRow: fixture.row, failBatch: fixture.batch, errorValue: failure}
			service := NewWorkerTrash(state, state, state, time.Now)
			outcome, err := service.HandleWorkerJob(context.Background(), ports.QueuedJob{Name: "AssetDeleteCheck", Queue: "backgroundTask"})
			if !errors.Is(err, failure) || outcome != "" || !state.closed || !reflect.DeepEqual(state.batches, fixture.want) {
				t.Fatalf("Failure boundary changed: %q %v closed=%v batches=%v", outcome, err, state.closed, state.batches)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	state := &workerTrashBoundary{count: 2500, failRow: -1, cancel: cancel}
	service := NewWorkerTrash(state, state, state, time.Now)
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: "AssetDeleteCheck", Queue: "backgroundTask"}); !errors.Is(err, context.Canceled) || !state.closed || !reflect.DeepEqual(state.batches, []int{1000}) {
		t.Fatalf("Cancellation failed to stop stream: %v closed=%v batches=%v", err, state.closed, state.batches)
	}
}

// TestWorkerTrashGuards 确认未知/提前取消不触发查询，配置失败先于读取资产，EmptyTrash 不依赖配置或时钟。
func TestWorkerTrashGuards(t *testing.T) {
	state := &workerTrashBoundary{failRow: -1}
	service := NewWorkerTrash(state, state, state, time.Now)
	for _, job := range []ports.QueuedJob{{Name: "AssetDelete", Queue: "backgroundTask"}, {Name: "AssetDeleteCheck", Queue: "nikonPairing"}} {
		if _, err := service.HandleWorkerJob(context.Background(), job); err == nil {
			t.Fatal("Unsupported deletion job acknowledged")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: "AssetDeleteCheck", Queue: "backgroundTask"}); !errors.Is(err, context.Canceled) {
		t.Fatal("Early cancellation lost")
	}
	if state.reads != 0 || state.streams != 0 {
		t.Fatal("Rejected task accessed storage")
	}
	state.configErr = errors.New("trash configuration unavailable")
	if _, err := service.HandleWorkerJob(context.Background(), ports.QueuedJob{Name: "AssetDeleteCheck", Queue: "backgroundTask"}); !errors.Is(err, state.configErr) || state.streams != 0 {
		t.Fatalf("Configuration failure did not stop asset read: %v", err)
	}
	service = NewWorkerTrash(state, nil, state, nil)
	outcome, err := service.HandleWorkerJob(context.Background(), ports.QueuedJob{Name: "AssetEmptyTrash", Queue: "backgroundTask"})
	if err != nil || outcome != domain.WorkerJobSuccess || state.selection.Mode != ports.WorkerTrashDeleted || len(state.batches) != 0 {
		t.Fatalf("Empty trash touched configuration/clock or queued empty batch: %q %v", outcome, err)
	}
}
