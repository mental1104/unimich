package domain

import "context"

// FutoSupportSettings 是新写入支持模式的原 DTO；remainingRuns 只允许 0..20，两个布尔字段必须显式提供。
type FutoSupportSettings struct {
	RemainingRuns int  `json:"remainingRuns"`
	StreamToFuto  bool `json:"streamToFuto"`
	IncludePaths  bool `json:"includePaths"`
}

// FutoSupportLine 是未经删改的单条实际子进程输出；本地保留路径，远端按 includePaths 决定是否脱敏。
type FutoSupportLine struct {
	Time    string `json:"time"`
	Stream  string `json:"stream"`
	Command string `json:"command"`
	Message string `json:"message"`
}

// FutoSupportOutcome 记录实际支持日志关闭结果；无远端会话时省略 sessionId，但保留两个丢弃计数。
type FutoSupportOutcome struct {
	SessionID         string `json:"sessionId,omitempty"`
	DroppedLines      int64  `json:"droppedLines"`
	LocalDroppedLines int64  `json:"localDroppedLines"`
}

// FutoSupportTrace 只观察本任务真实 stdout/stderr；不接收 argv 或含凭据的环境变量。
type FutoSupportTrace interface {
	// Record 接收实际 command 名称、stdout/stderr 流名及无行尾的 line；不接收参数或环境，不能阻塞子进程读取。
	Record(command, stream, line string)
}

// futoSupportContextKey 避免跨任务或其他上下文值覆盖支持日志会话。
type futoSupportContextKey struct{}

// WithFutoSupportTrace 为 ctx 派生任务私有 trace；关闭由任务执行器负责，取消语义保持 ctx 原样。
func WithFutoSupportTrace(ctx context.Context, trace FutoSupportTrace) context.Context {
	return context.WithValue(ctx, futoSupportContextKey{}, trace)
}

// FutoSupportTraceFromContext 返回当前任务 trace，没有支持模式则为 nil。
func FutoSupportTraceFromContext(ctx context.Context) FutoSupportTrace {
	trace, _ := ctx.Value(futoSupportContextKey{}).(FutoSupportTrace)
	return trace
}
