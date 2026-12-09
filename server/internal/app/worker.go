package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/searchunicode"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/observability"
	"github.com/redis/go-redis/v9"
)

// workerState 区分监督器存活与实际可消费；锁只保护公开状态，不跨数据库或网络操作持有。
type workerState struct {
	mutex sync.RWMutex
	phase string
	ready bool
}

// set 只在生命周期转换时输出日志，不为每秒维护检查产生重复 INFO。
func (s *workerState) set(phase string, ready bool) {
	s.mutex.Lock()
	changed := s.phase != phase
	s.phase, s.ready = phase, ready
	s.mutex.Unlock()
	if changed {
		slog.Info("Worker state changed", "state", phase)
	}
}

// health 输出监督器状态；readyz 另验证真实数据库/Redis 可用，不以 liveness 冒充可消费。
func (s *workerState) health(pool *pgxpool.Pool, client *redis.Client) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path != "/healthz" && r.URL.Path != "/readyz" {
			http.NotFound(w, r)
			return
		}
		s.mutex.RLock()
		phase, ready := s.phase, s.ready
		s.mutex.RUnlock()
		status := http.StatusOK
		if r.URL.Path == "/readyz" {
			ctx, cancel := context.WithTimeout(r.Context(), time.Second)
			defer cancel()
			if !ready || pool.Ping(ctx) != nil || client.Ping(ctx).Err() != nil {
				status = http.StatusServiceUnavailable
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(struct {
			Kind  string `json:"kind"`
			State string `json:"state"`
			Ready bool   `json:"ready"`
		}{"unimich-worker", phase, ready && status == http.StatusOK})
	})
}

// workerDelay 有界等待下一次维护/数据库重试，父进程退出时立即唤醒，不轮询空转。
func workerDelay(ctx context.Context) bool {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// RunWorker 装配独立 Go RAW worker 角色；不启动 API、cron、迁移或未实现队列。
// 生命周期复用共享后台租约与 621 恢复门禁；全部消费者实际退出后才释放租约。
func RunWorker(ctx context.Context, cfg config.Config, options config.Worker) error {
	if !options.Full && (len(options.Queues) != 1 || options.Queues[0] != "nikonPairing") {
		return errors.New("worker queue set is not implemented")
	}
	unicode := searchunicode.New(options.UnicodeBinary)
	if indices, err := unicode.SortedIndices(ctx, []string{"unimich"}); err != nil || len(indices) != 1 {
		return errors.New("worker requires ICU helper with sort support")
	}
	pg, err := pgxpool.ParseConfig("")
	if err != nil {
		return errors.New("invalid worker database defaults")
	}
	pg.ConnConfig.Host, pg.ConnConfig.Port, pg.ConnConfig.User, pg.ConnConfig.Password, pg.ConnConfig.Database = cfg.DBHost, cfg.DBPort, cfg.DBUser, cfg.DBPassword, cfg.DBName
	pg.ConnConfig.TLSConfig = nil
	pg.ConnConfig.Fallbacks = nil
	pg.ConnConfig.ConnectTimeout = 5 * time.Second
	pg.ConnConfig.RuntimeParams["application_name"] = "unimich-worker"
	pg.ConnConfig.Tracer = observability.QueryTracer{}
	pg.MaxConns = 4
	if options.Full {
		pg.MaxConns = 32
	}
	pool, err := pgxpool.NewWithConfig(ctx, pg)
	if err != nil {
		return errors.New("worker database setup failed")
	}
	defer pool.Close()
	bus, err := events.NewConfigBus(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return err
	}
	defer bus.Close()
	probe := redis.NewClient(&redis.Options{Addr: cfg.RedisAddress, Username: cfg.RedisUsername, Password: cfg.RedisPassword, DB: cfg.RedisDB, ContextTimeoutEnabled: true})
	defer probe.Close()
	metrics := observability.NewWorkerMetrics(options.JobMetrics)
	store := postgres.NewIdentityStore(pool)
	lifecycle := application.NewRawPairingLifecycle(metrics, store)
	handler := application.NewRawPairing(postgres.NewRawPairingStore(pool, unicode), bus)
	execution := application.NewWorkerExecution(handler, lifecycle, store, lifecycle)
	runtimeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	status := &workerState{}
	status.set("starting", false)
	servers := []*http.Server{}
	serveErrors := make(chan error, 2)
	// 先取得全部监听端口；绑定失败时尚未消费任务，已创建的服务由 defer 回收。
	defer func() {
		for _, server := range servers {
			shutdown, stop := context.WithTimeout(context.Background(), 3*time.Second)
			_ = server.Shutdown(shutdown)
			stop()
		}
	}()
	startServer := func(address string, handler http.Handler) error {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			return err
		}
		server := &http.Server{Handler: handler, ReadHeaderTimeout: 3 * time.Second}
		servers = append(servers, server)
		go func() {
			if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				serveErrors <- err
				cancel()
			}
		}()
		return nil
	}
	if err := startServer(options.HealthAddress, status.health(pool, probe)); err != nil {
		return err
	}
	if options.JobMetrics {
		if err := startServer(options.MetricsAddress, metrics); err != nil {
			return err
		}
	}
	for runtimeCtx.Err() == nil {
		attempt, stop := context.WithTimeout(runtimeCtx, 5*time.Second)
		lease, err := postgres.AcquireWorkerLease(attempt, pool)
		stop()
		if err != nil {
			status.set("database-unavailable", false)
			if !workerDelay(runtimeCtx) {
				break
			}
			continue
		}
		if lease == nil {
			status.set("maintenance-paused", false)
			if !workerDelay(runtimeCtx) {
				break
			}
			continue
		}
		if options.Full {
			err = runCompleteWorkerLease(runtimeCtx, cfg, lease, pool, probe, bus, metrics, unicode, status)
		} else {
			err = runWorkerLease(runtimeCtx, cfg, lease, execution, status)
		}
		closeErr := lease.Close()
		if err != nil {
			return err
		}
		if closeErr != nil && runtimeCtx.Err() == nil {
			status.set("database-unavailable", false)
		}
		if !workerDelay(runtimeCtx) {
			break
		}
	}
	status.set("stopped", false)
	select {
	case err := <-serveErrors:
		return err
	default:
		return nil
	}
}

// runWorkerLease 在已取得租约后消费原队列，每秒检查维护状态；故障立即 Abort，普通信号走宽限退出。
// 返回前必须等待实际消费者结束，不把取消信号当作任务或线程已退出。
func runWorkerLease(ctx context.Context, cfg config.Config, lease *postgres.WorkerLease, execution *application.WorkerExecution, status *workerState) error {
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: cfg.RedisAddress, Username: cfg.RedisUsername, Password: cfg.RedisPassword, Database: cfg.RedisDB, Queue: "nikonPairing", ShutdownGrace: 2500 * time.Millisecond}, execution.Run)
	if err != nil {
		return err
	}
	defer consumer.Close()
	child, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- consumer.Run(child) }()
	status.set("running", true)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			status.set("stopping", false)
			stop()
			err := <-done
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		case err := <-done:
			status.set("consumer-stopped", false)
			if ctx.Err() != nil && (err == nil || errors.Is(err, context.Canceled)) {
				return nil
			}
			if err == nil {
				return errors.New("worker consumer stopped unexpectedly")
			}
			return err
		case <-ticker.C:
			// 信号退出不取消租约查询，避免尚在宽限内的任务因为探针取消提前丢失共享锁。
			check, finish := context.WithTimeout(context.Background(), time.Second)
			available, err := lease.Check(check)
			finish()
			if err != nil || !available {
				status.set("maintenance-paused", false)
				consumer.Abort()
				_ = <-done
				return nil
			}
		}
	}
}
