package jobqueue

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/observability"
	bullmq "github.com/taskforcesh/bullmq-go"
	"log/slog"
	"time"
)

// addObserved 完全透传原队列、负载与选项，只记录实际返回的任务 ID 与请求编号。
// 成功代表投递完成，不代表 worker 已执行；不向 BullMQ 数据添加字段，不读取或输出任务负载。
func addObserved(ctx context.Context, q *bullmq.Queue, name string, data any, opts *bullmq.JobOptions) (*bullmq.Job, error) {
	start := time.Now()
	row, err := q.Add(ctx, name, data, opts)
	attrs := []slog.Attr{slog.String("queue", q.Name()), slog.String("job", name), slog.Int64("duration_ms", time.Since(start).Milliseconds())}
	if err != nil {
		observability.RecordError(ctx, err)
		slog.LogAttrs(ctx, slog.LevelError, "Worker job enqueue failed", append(attrs, observability.ErrorAttrs(err)...)...)
	} else {
		attrs = append(attrs, slog.String("job_id", row.ID))
		slog.LogAttrs(ctx, slog.LevelInfo, "Worker job enqueued", attrs...)
	}
	return row, err
}
