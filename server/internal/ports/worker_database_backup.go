package ports

import (
	"context"
	"io"
	"time"
)

// WorkerDatabaseBackupPolicy 是原 backup.database 配置投影；任务本身不受 Enabled 限制，开关只控制 cron。
type WorkerDatabaseBackupPolicy struct {
	Enabled        bool
	CronExpression string
	KeepLastAmount float64
}

// WorkerDatabaseBackupConfig 在 ctx 下按 cached 读取共享配置，清理时必须 false 强制刷新。
type WorkerDatabaseBackupConfig interface {
	WorkerDatabaseBackupPolicy(ctx context.Context, cached bool) (WorkerDatabaseBackupPolicy, error)
}

// WorkerDatabaseBackupVersion 读取实际服务器版本；不使用客户端版本冒充服务器版本。
type WorkerDatabaseBackupVersion interface {
	WorkerDatabaseBackupVersion(ctx context.Context) (string, error)
}

// WorkerDatabaseBackupCommands 是原固定子进程参数；密码只放 Environment，不用于诊断或路径。
type WorkerDatabaseBackupCommands struct {
	Binary                      string
	Arguments                   []string
	Password, Username, Version string
	Major                       int
}

// WorkerDatabaseBackupConnection 保留原 URL 或散连接参数；URL 仅删除原拒绝的 uselibpqcompat。
type WorkerDatabaseBackupConnection struct {
	URL                                string
	Username, Password, Host, Database string
	Port                               uint16
}

// WorkerDatabaseBackupRunner 使用真实 pg_dump/压缩器写入原临时文件并原子发布；不执行恢复或迁移。
type WorkerDatabaseBackupRunner interface {
	RunWorkerDatabaseBackup(ctx context.Context) (string, error)
}

// WorkerDatabaseBackupRetention 真实枚举/顺序删除原备份；name 集合只来自本次隔离根或部署媒体根。
type WorkerDatabaseBackupRetention interface {
	DatabaseDumpNames(context.Context) ([]string, error)
	DeleteDatabaseDumpFiles(context.Context, []string) error
}

// WorkerDatabaseBackupClock 是用于原本地时区文件名的可注入时钟，不影响进程超时。
type WorkerDatabaseBackupClock func() time.Time

// WorkerDatabaseBackupLeadership 对应原42配置初始化长期单例锁；作业主体本身不额外获取互斥锁。
type WorkerDatabaseBackupLeadership interface {
	TryWorkerDatabaseBackupLeadership(ctx context.Context) (bool, error)
}

// WorkerDatabaseBackupJobs 保留原 DatabaseBackup 去重任务，ctx 取消终止实际生产。
type WorkerDatabaseBackupJobs interface {
	QueueWorkerDatabaseBackup(ctx context.Context) error
}

// WorkerDatabaseBackupSchedule 创建/更新原backupDatabase本地cron；ctx为角色生命周期，tick可重叠但每次只是入队。
type WorkerDatabaseBackupSchedule interface {
	ConfigureWorkerDatabaseBackup(ctx context.Context, expression string, enabled bool, tick func(context.Context) error) error
}

// WorkerDatabaseBackupFiles 复用原临时发布/枚举/清理端口，只增加原flush:true流式输出关闭保证。
type WorkerDatabaseBackupFiles interface {
	FutoDatabaseDumpFiles
	CreateWorkerDatabaseDump(ctx context.Context, name string) (io.WriteCloser, error)
}
