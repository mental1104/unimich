package application

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// workerRouteProbe 仅记录路由交付的任务，不作为任何业务完成证据或真实适配替身。
type workerRouteProbe struct{ jobs []ports.QueuedJob }

// HandleWorkerJob 记录传入值供路由单测核对；返回固定状态仅限本单测。
func (p *workerRouteProbe) HandleWorkerJob(_ context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	p.jobs = append(p.jobs, job)
	return domain.WorkerJobSuccess, nil
}

// workerRouteBodies 为路由层测试提供全部明确分组，单个probe保留委派次数和原负载。
func workerRouteBodies(p *workerRouteProbe) WorkerBodies {
	return WorkerBodies{
		Background: BackgroundWorkerHandlers{Maintenance: p, PersonCleanup: p, AuditCleanup: p, Trash: p, AssetDelete: p, FileDelete: p, UserDeleteCheck: p, UserDelete: p, HLSCleanup: p, MemoryGenerate: p, VersionCheck: p},
		Sidecar:    SidecarWorkerHandlers{Selection: p, Write: p}, Metadata: p, Raw: p, Video: p, FaceDetection: p, FacialRecognition: p, SmartSearch: p, Duplicates: p, ThumbnailsQueue: p, AssetThumbnails: p, PersonThumbnails: p, Template: p, Migration: p, Library: p, Notifications: p, Backup: p, OCR: p, Workflow: p, Integrity: p,
	}
}

// TestWorkerRoutesMatchInventory 按源装饰器清单逐个验证全部68注册、原禁用队列和原负载，避免手写路由遗漏/串线。
// 此测试只确认路由层，所有真实业务/SQL/消费者仍需各自证据，不增加业务完成数。
func TestWorkerRoutesMatchInventory(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "engineering", "go-worker", "inventory.json"))
	if err != nil {
		t.Fatal(err)
	}
	var inventory struct {
		HandlerCount int
		Queues       []struct {
			WireName string
			Disabled bool `json:"disabledByDefault"`
			Handlers []struct{ Job, Queue string }
		}
	}
	if err = json.Unmarshal(raw, &inventory); err != nil {
		t.Fatal(err)
	}
	if inventory.HandlerCount != 68 {
		t.Fatal("Review changed original worker inventory")
	}
	probe := &workerRouteProbe{}
	router, err := NewWorkerBodyRouter(workerRouteBodies(probe))
	if err != nil {
		t.Fatal(err)
	}
	actual := map[string]string{}
	for _, route := range router.Routes() {
		actual[route.Name] = route.Queue
	}
	expected := map[string]string{}
	for _, queue := range inventory.Queues {
		for _, entry := range queue.Handlers {
			expected[entry.Job] = entry.Queue
			t.Run(entry.Job, func(t *testing.T) {
				before := len(probe.jobs)
				data := json.RawMessage(`{"id":"synthetic-route","extra":{"preserve":true}}`)
				outcome, err := router.HandleWorkerJob(context.Background(), ports.QueuedJob{Queue: "incoming-original-queue", Name: entry.Job, Data: data})
				if err != nil {
					t.Fatal(err)
				}
				if queue.Disabled {
					if outcome != domain.WorkerJobSkipped || len(probe.jobs) != before {
						t.Fatal("disabled queue executed a body")
					}
					return
				}
				if outcome != domain.WorkerJobSuccess || len(probe.jobs) != before+1 {
					t.Fatal("expected one real body delegation")
				}
				got := probe.jobs[before]
				if got.Name != entry.Job || got.Queue != entry.Queue || !reflect.DeepEqual(got.Data, data) {
					t.Fatalf("route changed task: %+v", got)
				}
			})
		}
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("registered routes differ: actual=%v expected=%v", actual, expected)
	}
	copy := router.Routes()
	copy[0].Name = "mutated-copy"
	if reflect.DeepEqual(copy, router.Routes()) {
		t.Fatal("public route snapshot aliases internal state")
	}
}

// TestWorkerRouteGuards 验证未完成分组不能构造全角色、未知名称沿原skipped、取消不启动业务。
func TestWorkerRouteGuards(t *testing.T) {
	p := &workerRouteProbe{}
	bodies := workerRouteBodies(p)
	bodies.OCR = nil
	if _, err := NewWorkerBodyRouter(bodies); err == nil {
		t.Fatal("incomplete role was accepted")
	}
	router, err := NewWorkerBodyRouter(workerRouteBodies(p))
	if err != nil {
		t.Fatal(err)
	}
	if outcome, err := router.HandleWorkerJob(context.Background(), ports.QueuedJob{Name: "unknown-legacy-job"}); err != nil || outcome != domain.WorkerJobSkipped || len(p.jobs) != 0 {
		t.Fatal("unknown job behavior changed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := router.HandleWorkerJob(ctx, ports.QueuedJob{Name: "SmartSearch"}); err == nil || len(p.jobs) != 0 {
		t.Fatal("cancelled role executed business")
	}
}
