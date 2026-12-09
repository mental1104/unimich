package ports

import (
	"context"
	"encoding/json"
)

// WorkerStorageBootstrapOptions 保留原未经默认值替换的环境信息；空MediaLocation启用实际挂载候选检测。
type WorkerStorageBootstrapOptions struct {
	MediaLocation          string
	IgnoreMountCheckErrors bool
}

// WorkerStorageBootstrapSession 绑定实际持锁连接，迁移自身另开同连接事务，元数据保存仍在迁移事务提交之后。
type WorkerStorageBootstrapSession interface {
	StorageBootstrapMetadata(context.Context, string) (json.RawMessage, error)
	SetStorageBootstrapMetadata(context.Context, string, json.RawMessage) error
	StorageBootstrapSamples(context.Context) ([]string, error)
	MigrateStorageBootstrapPaths(context.Context, string, string) error
}

// WorkerStorageBootstrapStore 提供原300/700会话锁，不允许把系统挂载检测和路径迁移改成无锁启动。
type WorkerStorageBootstrapStore interface {
	WithWorkerStorageBootstrapLock(context.Context, int64, func(WorkerStorageBootstrapSession) error) error
}

// WorkerStorageBootstrapFiles 仅管理六个固定系统文件夹的.immich标记，不提供原片删除/移动能力。
type WorkerStorageBootstrapFiles interface {
	StorageBootstrapExists(context.Context, string) (bool, error)
	CreateStorageBootstrapMount(context.Context, string, []byte) error
	ReadStorageBootstrapMount(context.Context, string) error
	WriteStorageBootstrapMount(context.Context, string, []byte) error
}
