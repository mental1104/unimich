package domain

// WorkerLogSettings 是原环境覆盖/系统日志开关计算后的进程设置；关闭时 Level 为空，不保存完整配置。
type WorkerLogSettings struct {
	Enabled bool
	Level   string
}
