package app

import (
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"log/slog"
	"sync"
	"time"
)

const auditStart = "00000000-0000-0000-0000-000000000000"

// 每次只读一小批旧记录。服务重启时已确认或已投递的资产不会再次命中。
func (w *workerTimelineRuntime) auditDates(ctx context.Context, store *postgres.WorkerTimelineStore, files *storage.WorkerTimelineFiles) {
	after := auditStart
	for ctx.Err() == nil {
		delay := time.Second
		next, err := w.auditDatePage(ctx, store, files, after)
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("Timeline EXIF audit deferred")
			}
			delay = time.Minute
		} else if next == "" {
			after = auditStart
			delay = 10 * time.Minute
		} else {
			after = next
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (w *workerTimelineRuntime) auditDatePage(ctx context.Context, store *postgres.WorkerTimelineStore, files *storage.WorkerTimelineFiles, after string) (string, error) {
	control, err := w.queue.Control(ctx)
	if err != nil || !control.Enabled || !control.Backfill || control.Paused {
		return "", err
	}
	page, err := store.TimelineAuditPage(ctx, after)
	if err != nil || len(page) == 0 {
		return "", err
	}
	// 两路只读协助，给日期写入留出槽位。没有授权快照时仍沿用原有批量读取。
	confirmed := make([]bool, len(page))
	var wg sync.WaitGroup
	for slot := 0; slot < 2; slot++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := slot; i < len(page) && ctx.Err() == nil; i += 2 {
				r := page[i]
				if !r.Restore {
					confirmed[i] = application.ValidOriginalDate(files.RemoteOriginalDate(ctx, r.ID, r.Path))
				}
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	paths := make([]string, 0, len(page))
	for i, r := range page {
		if !r.Restore && !confirmed[i] {
			paths = append(paths, r.Path)
		}
	}
	dates, err := files.OriginalDates(ctx, paths)
	if err != nil {
		return "", err
	}
	for i, r := range page {
		present := confirmed[i] || (!r.Restore && application.ValidOriginalDate(dates[r.Path]))
		if !present {
			job, e := w.queue.Job(ctx, r.ID)
			if e != nil {
				return "", e
			}
			if job.Exists {
				continue
			}
		}
		updated, e := store.RecordTimelineAudit(ctx, r, present)
		if e != nil {
			return "", e
		}
		if updated && !present {
			if e = w.queue.Add(ctx, r.ID); e != nil {
				return "", e
			}
		}
	}
	return page[len(page)-1].ID, nil
}
