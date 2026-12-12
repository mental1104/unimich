// Unimich 独立 Go worker 入口；只消费明确选择且已实现的队列，不启动 API。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/history"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/mental1104/immich/server/internal/app"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/observability"
)

// main 将配置/依赖失败映射为非零退出；探针先分流，不创建连接池或第二个消费者。
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--history-bridge" {
		if history.Bridge() != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && (os.Args[1] == "--healthcheck" || os.Args[1] == "--readycheck") {
		path := "/healthz"
		if os.Args[1] == "--readycheck" {
			path = "/readyz"
		}
		if workerHealthCheck(path) != nil {
			os.Exit(1)
		}
		return
	}
	if err := observability.Configure(os.Stderr, os.Getenv("IMMICH_LOG_LEVEL")); err != nil {
		os.Exit(1)
	}
	if len(os.Args) != 1 {
		slog.Error("Usage: unimich-worker [--healthcheck]")
		os.Exit(2)
	}
	if err := run(); err != nil {
		slog.Error("Go worker stopped", "error", err)
		os.Exit(1)
	}
}

// run 在 SIGINT/SIGTERM 下运行独立 worker；先验证接管范围，再读取连接配置，不执行迁移。
func run() error {
	options, err := config.LoadWorker()
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// 运维SIGUSR1只抓取有界协程栈，不终止进程、不触发业务重试；用于实际启动阻塞定位。
	diagnostics := make(chan os.Signal, 1)
	signal.Notify(diagnostics, syscall.SIGUSR1)
	defer signal.Stop(diagnostics)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-diagnostics:
				slog.Warn("Worker goroutine snapshot requested")
				buffer := make([]byte, 1<<20)
				_, _ = os.Stderr.Write(buffer[:runtime.Stack(buffer, true)])
			}
		}
	}()
	slog.Info("Starting Go worker", "queues", options.Queues)
	if err := history.Listen(ctx); err != nil {
		slog.Warn("History helper unavailable")
	}
	return app.RunWorker(ctx, cfg, options)
}

// workerHealthCheck 只对本容器内部监督器发出有界 HTTP 请求，校验角色标记而不是只看端口存活。
func workerHealthCheck(path string) error {
	address, err := config.WorkerHealthAddress()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+path, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("worker health probe failed")
	}
	var body struct{ Kind string }
	if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&body); err != nil {
		return err
	}
	if body.Kind != "unimich-worker" {
		return errors.New("unexpected health role")
	}
	return nil
}
