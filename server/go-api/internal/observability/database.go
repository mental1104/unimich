package observability

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"log/slog"
	"strings"
	"time"
)

type queryKey struct{}

// queryState 只记录 SQL 静态查询名和计时，不记录参数或连接凭据。
type queryState struct {
	started time.Time
	name    string
}

// QueryTracer 关联 pgx 查询失败与 HTTP 请求，避免应用层转换错误后丢失根因。
type QueryTracer struct{}

// TraceQueryStart 从 sqlc 静态注释提取查询名；手写 SQL 仅保留操作首词，ctx 保留原请求编号。
func (QueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	name := "SQL"
	fields := strings.Fields(data.SQL)
	if len(fields) > 2 && fields[0] == "--" && fields[1] == "name:" {
		name = fields[2]
	} else if len(fields) > 0 {
		word := strings.ToUpper(fields[0])
		for _, v := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "BEGIN", "COMMIT", "ROLLBACK", "WITH", "TRUNCATE"} {
			if word == v {
				name = v
				break
			}
		}
	}
	return context.WithValue(ctx, queryKey{}, queryState{time.Now(), name})
}

// TraceQueryEnd 正常查询 DEBUG、慢查询 WARN、失败 ERROR；取消连接记 WARN，HTTP 错误出口仍保留同一根因。
func (QueryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	state, ok := ctx.Value(queryKey{}).(queryState)
	if !ok {
		return
	}
	elapsed := time.Since(state.started)
	level := slog.LevelDebug
	attrs := []slog.Attr{slog.String("query", state.name), slog.Int64("duration_ms", elapsed.Milliseconds())}
	if elapsed >= time.Second {
		level = slog.LevelWarn
	}
	if data.Err != nil {
		RecordError(ctx, data.Err)
		level = slog.LevelError
		// 判重并发命中唯一键可能被业务正常转为 duplicate；最终 HTTP 500 仍会记录同一根因。
		var pg *pgconn.PgError
		if errors.As(data.Err, &pg) && pg.Code == "23505" {
			level = slog.LevelDebug
		}
		if ctx.Err() != nil {
			level = slog.LevelWarn
		}
		attrs = append(attrs, ErrorAttrs(data.Err)...)
	}
	slog.LogAttrs(ctx, level, "Database query completed", attrs...)
}
