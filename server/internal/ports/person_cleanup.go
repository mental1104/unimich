package ports

import "context"

// WorkerPersonThumbnail 是数据库实际删除的人物版本及派生图登记，不从任务负载接受文件路径。
type WorkerPersonThumbnail struct{ OwnerID, GroupID, Path string }

// PersonCleanupStore 为全局后台清理保留原人物/组/聚类的顺序及各语句独立提交边界。
// 与面向用户的 PersonStore 权限接口分开，不能让 API 请求使用全局删除方法。
type PersonCleanupStore interface {
	// WorkerPeopleWithoutFaces 返回原 LEFT JOIN/WHERE/HAVING 选中的组 ID，保留共享版本带来的重复。
	WorkerPeopleWithoutFaces(ctx context.Context) ([]string, error)
	// DeleteWorkerPersonVersions 删除 groups 中的所有 owner 版本，返回实际删除行供后续文件处理。
	// groups 为空不得访问数据库；ctx 取消或 PG 错误中断当前语句，不回滚先前批次。
	DeleteWorkerPersonVersions(ctx context.Context, groups []string) ([]WorkerPersonThumbnail, error)
	// DeleteWorkerEmptyPersonGroups 删除没有人物版本的组，返回行数；外键级联由原数据库维护。
	DeleteWorkerEmptyPersonGroups(ctx context.Context) (int64, error)
	// DeleteWorkerOrphanedClusterGroups 删除没有任何 user 引用的聚类，包括原未过滤软删除用户的语义。
	DeleteWorkerOrphanedClusterGroups(ctx context.Context) (int64, error)
}
