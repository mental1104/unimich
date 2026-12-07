// Unimich Go API 入口：读取进程配置，装配依赖，收到 SIGINT/SIGTERM 后优雅关闭。
package main

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/panorama"
	"github.com/mental1104/immich/server/go-api/internal/app"
	"github.com/mental1104/immich/server/go-api/internal/config"
	"github.com/mental1104/immich/server/go-api/internal/observability"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata"
)

// main 管理整个进程生命周期，错误日志只输出启动阶段和错误类型，避免泄漏连接凭据。
func main() {
	// 容器探针必须在应用装配之前分流，避免旧 Compose 健康检查启动第二个服务。
	if len(os.Args) == 2 && os.Args[1] == "--healthcheck" {
		if healthCheck(context.Background(), localHealthAddress()) != nil {
			os.Exit(1)
		}
		return
	}
	// 内部渲染进程先分流，不能初始化API、连接数据库或抢占服务端口。
	if len(os.Args) > 1 && os.Args[1] == "--panorama-render" {
		os.Exit(panorama.WorkerExit(os.Args[2:]))
	}
	if err := observability.Configure(os.Stderr, os.Getenv("IMMICH_LOG_LEVEL")); err != nil {
		slog.Error("Logging configuration failed")
		os.Exit(1)
	}
	if err := run(); err != nil {
		slog.Error("Go API stopped", "error", err.Error())
		os.Exit(1)
	}
}

// run 加载配置并创建信号控制的 context；返回启动或退出错误，所有连接由装配层回收。
func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	slog.Info("Starting Go API")
	if len(os.Args) == 2 && os.Args[1] == "--restore-health-check" {
		return app.RunHealthProbe(ctx, cfg)
	}
	return app.Run(ctx, cfg)
}
