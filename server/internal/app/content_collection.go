package app

import (
	"context"
	contentstorage "github.com/mental1104/immich/server/internal/adapters/content"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"log/slog"
	"time"
)

// startContentCollection 处理删除/崩溃留下的无引用内容；每轮最多32项、10秒，不扫描历史原片。
// probe不启动此维护。关闭时先停止清理，再释放目录池和文件句柄。
func startContentCollection(parent context.Context, catalog *postgres.ContentCatalog, files *storage.ContentFiles) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	collector := contentstorage.NewCollector(catalog, files)
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			phase, stop := context.WithTimeout(ctx, 10*time.Second)
			err := collector.Collect(phase, 32)
			stop()
			if err != nil && ctx.Err() == nil {
				slog.Warn("Content collection deferred")
			}
		}
	}()
	return func() { cancel(); <-done }
}
