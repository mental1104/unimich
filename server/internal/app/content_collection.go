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

// startPhotoRecheck 与回收任务分开计时，停止时等待当前文件释放后再关闭存储。
func startPhotoRecheck(parent context.Context, catalog *postgres.ContentCatalog, files *storage.ContentFiles) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			phase, stop := context.WithTimeout(ctx, 20*time.Second)
			verified, failed, err := catalog.RecheckPhotos(phase, files)
			stop()
			if ctx.Err() != nil {
				return
			}
			if err != nil || failed > 0 {
				slog.Warn("Photo inventory recheck deferred", "verified", verified, "unverified", failed, "error", err != nil)
			} else if verified > 0 {
				slog.Info("Photo inventory rechecked", "verified", verified)
			}
			timer.Reset(30 * time.Second)
		}
	}()
	return func() { cancel(); <-done }
}
