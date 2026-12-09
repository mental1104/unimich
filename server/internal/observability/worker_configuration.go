package observability

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"log/slog"
)

// WorkerSettingsLogger 应用 worker 核心配置计算后的日志等级，不拥有输出句柄或改变 text/JSON 格式。
type WorkerSettingsLogger struct{}

// ConfigureWorkerLogging 在 ctx 有效时设置进程等级，随后按新等级输出诊断；关闭日志时该 INFO 同样被过滤。
func (WorkerSettingsLogger) ConfigureWorkerLogging(ctx context.Context, settings domain.WorkerLogSettings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	SetLevel(settings.Level, settings.Enabled)
	slog.Info("Log level configured", "level", settings.Level, "enabled", settings.Enabled)
	return nil
}
