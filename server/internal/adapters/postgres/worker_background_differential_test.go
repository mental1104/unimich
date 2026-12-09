package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/observability"
	"github.com/mental1104/immich/server/internal/ports"
)

// backgroundLifecycleFixture 保存明确的业务/监听器故障边界，不伪装已调用实际后台业务处理器。
type backgroundLifecycleFixture struct {
	Name, Job, Group, Outcome, Stage, Setup, Error string
	HandlerError, Disabled                         bool
	Trace                                          [][]string
	Metrics                                        map[string]int
}

// backgroundLifecycleProbe 记录事件顺序并委托真实指标和管理员查询；单个测试串行调用，无后台 goroutine。
type backgroundLifecycleProbe struct {
	fixture backgroundLifecycleFixture
	trace   [][]string
	metrics *observability.WorkerMetrics
	admins  *WorkerJobAdmins
}

// record 在 stage 端口边界记录调用并注入原 fixture 对应错误，返回 nil 时才执行真实指标。
func (p *backgroundLifecycleProbe) record(stage string) error {
	p.trace = append(p.trace, []string{stage})
	if p.fixture.Stage == stage {
		return errors.New("background fixture " + stage + " failure")
	}
	return nil
}

// JobStarted 在 ctx 下记录原开始监听器，并更新当前 job 队列的活动量。
func (p *backgroundLifecycleProbe) JobStarted(ctx context.Context, job ports.QueuedJob) error {
	if err := p.record("start"); err != nil {
		return err
	}
	return p.metrics.JobStarted(ctx, job)
}

// JobSucceeded 记录成功事件的到达，实际计数仍由真实 metrics 判断 outcome 是否显式状态。
func (p *backgroundLifecycleProbe) JobSucceeded(ctx context.Context, job ports.QueuedJob, outcome domain.WorkerJobOutcome) error {
	if err := p.record("success"); err != nil {
		return err
	}
	return p.metrics.JobSucceeded(ctx, job, outcome)
}

// JobErrored 记录错误指标监听器；cause 原样交给真实实现，不产生额外通知。
func (p *backgroundLifecycleProbe) JobErrored(ctx context.Context, job ports.QueuedJob, cause error) error {
	if err := p.record("error"); err != nil {
		return err
	}
	return p.metrics.JobErrored(ctx, job, cause)
}

// JobCompleted 记录 finally 阶段并回收活动量，可注入 finally 错误以核验覆盖关系。
func (p *backgroundLifecycleProbe) JobCompleted(ctx context.Context, job ports.QueuedJob) error {
	if err := p.record("complete"); err != nil {
		return err
	}
	return p.metrics.JobCompleted(ctx, job)
}

// HasAdmin 在 ctx 下委托真实完整 PG 查询，查询失败后不记录虚假的日志或失败计数。
func (p *backgroundLifecycleProbe) HasAdmin(ctx context.Context) (bool, error) {
	p.trace = append(p.trace, []string{"admin"})
	return p.admins.HasAdmin(ctx)
}

// backgroundGroupHandler 标记实际被路由到的分组；仅业务端口结果由 fixture 控制。
type backgroundGroupHandler struct {
	probe *backgroundLifecycleProbe
	group string
}

// HandleWorkerJob 记录完整 job 名与固定分组，返回 fixture 业务状态或普通错误，不访问生产数据。
func (h backgroundGroupHandler) HandleWorkerJob(_ context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	h.probe.trace = append(h.probe.trace, []string{"handler", h.group, job.Name})
	if h.probe.fixture.HandlerError {
		return "", errors.New("background fixture handler failure")
	}
	return domain.WorkerJobOutcome(h.probe.fixture.Outcome), nil
}

// backgroundLogHandler 仅捕获当前生命周期的错误日志，避免比较语言运行时的堆栈/时间格式。
type backgroundLogHandler struct{ probe *backgroundLifecycleProbe }

// Enabled 开启测试错误日志；ctx/level 不改变 fixture 中原日志调用是否发生。
func (h backgroundLogHandler) Enabled(context.Context, slog.Level) bool { return true }

// Handle 在 ctx 下记录生命周期的诊断日志，其余诊断不参与事件顺序对照。
func (h backgroundLogHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "Unable to run job handler" {
		h.probe.trace = append(h.probe.trace, []string{"log"})
	}
	return nil
}

// WithAttrs 借用同一个记录器；测试只比较日志发生顺序，不比较属性编码。
func (h backgroundLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

// WithGroup 保留同一个记录器，不创建业务 goroutine 或额外事件。
func (h backgroundLogHandler) WithGroup(string) slog.Handler { return h }

// TestWorkerBackgroundAgainstTypeScript 的 t 对照原装饰器事件链与 Go 完整静态路由。
// 使用真实管理员 SQL 和指标输出，业务处理器为显式端口记录器，不计为 17 项业务重新验收。
func TestWorkerBackgroundAgainstTypeScript(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_BACKGROUND_TEST") != "isolated" {
		t.Skip("Run isolated background lifecycle harness")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	raw, err := os.ReadFile(os.Getenv("UNIMICH_WORKER_BACKGROUND_REFERENCE"))
	if err != nil {
		t.Fatal(err)
	}
	var reference struct{ Cases []backgroundLifecycleFixture }
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 112 {
		t.Fatalf("Incomplete background reference: %d", len(reference.Cases))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	control, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close(ctx)
	originalLogger := slog.Default()
	defer slog.SetDefault(originalLogger)
	for _, f := range reference.Cases {
		t.Run(f.Name, func(t *testing.T) {
			if _, err := control.Exec(ctx, f.Setup); err != nil {
				t.Fatal(err)
			}
			pool, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			p := &backgroundLifecycleProbe{fixture: f, trace: [][]string{}, metrics: observability.NewWorkerMetrics(!f.Disabled), admins: NewWorkerJobAdmins(pool)}
			slog.SetDefault(slog.New(backgroundLogHandler{p}))
			handlers := application.BackgroundWorkerHandlers{Maintenance: backgroundGroupHandler{p, "Maintenance"}, PersonCleanup: backgroundGroupHandler{p, "PersonCleanup"}, AuditCleanup: backgroundGroupHandler{p, "AuditCleanup"}, Trash: backgroundGroupHandler{p, "Trash"}, AssetDelete: backgroundGroupHandler{p, "AssetDelete"}, FileDelete: backgroundGroupHandler{p, "FileDelete"}, UserDeleteCheck: backgroundGroupHandler{p, "UserDeleteCheck"}, UserDelete: backgroundGroupHandler{p, "UserDelete"}, HLSCleanup: backgroundGroupHandler{p, "HLSCleanup"}, MemoryGenerate: backgroundGroupHandler{p, "MemoryGenerate"}, VersionCheck: backgroundGroupHandler{p, "VersionCheck"}}
			runner, err := application.NewWorkerBackgroundTasks(handlers, p, p)
			if err != nil {
				t.Fatal(err)
			}
			err = runner.Run(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: f.Job, Data: json.RawMessage(`{"fixture":true}`), Attempt: 1, MaxAttempts: 2})
			message := ""
			if err != nil {
				message = err.Error()
			}
			if message != f.Error || !reflect.DeepEqual(p.trace, f.Trace) {
				t.Fatalf("Background result mismatch: %q %v want %q %v", message, p.trace, f.Error, f.Trace)
			}
			response := httptest.NewRecorder()
			p.metrics.ServeHTTP(response, httptest.NewRequest("GET", "/metrics", nil))
			metrics := map[string]int{}
			for _, line := range strings.Split(response.Body.String(), "\n") {
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				name, _, ok := strings.Cut(line, "{")
				if !ok {
					t.Fatal("Metric labels missing")
				}
				_, value, _ := strings.Cut(line, "} ")
				number, err := strconv.Atoi(value)
				if err != nil {
					t.Fatal(err)
				}
				metrics[name] = number
			}
			if !reflect.DeepEqual(metrics, f.Metrics) {
				t.Fatalf("Metrics mismatch: %v want %v", metrics, f.Metrics)
			}
			// 未知任务必须在吞错层之前拒绝；测试仅核验边界，真实 Redis failed 状态另行验证。
			p.trace = nil
			for _, job := range []ports.QueuedJob{{Queue: "backgroundTask", Name: "FutureJob"}, {Queue: "backgroundTask", Name: "DatabaseBackup"}, {Queue: "thumbnailGeneration", Name: "AssetDelete"}} {
				var permanent *domain.UnrecoverableJobError
				if err := runner.Run(ctx, job); !errors.As(err, &permanent) {
					t.Fatalf("Unknown job was acknowledged: %v", err)
				}
			}
			stopped, stop := context.WithCancel(ctx)
			stop()
			if err := runner.Run(stopped, ports.QueuedJob{Queue: "backgroundTask", Name: "TagCleanup"}); !errors.Is(err, context.Canceled) {
				t.Fatal("Early cancellation lost")
			}
			if len(p.trace) != 0 {
				t.Fatal("Rejected jobs reached lifecycle")
			}
		})
	}
}
