package ports

import "context"

// WorkerDatabaseMigrations 只运行保留原名/原内容的历史迁移及原schema比较；不启动TypeScript业务worker。
// 所有操作由外层持有200锁；ctx取消必须等待维护进程和数据库连接实际退出。
type WorkerDatabaseMigrations interface {
	RunWorkerDatabaseMigrations(context.Context, string) (int, error)
	CheckWorkerSchemaDrift(context.Context, string) ([]string, error)
}

// WorkerDatabaseBootstrapState 是真实数据库启动后的向量扩展及原进程内probes；不是默认猜测的健康状态。
type WorkerDatabaseBootstrapState struct {
	Extension              string
	CLIPProbes, FaceProbes int
	Migrations             int
}
