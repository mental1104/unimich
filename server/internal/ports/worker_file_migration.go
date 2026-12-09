package ports

import (
	"context"
	"iter"
	"time"
)

// WorkerMigrationFile 是原文件快照；只迁移明确未编辑的派生文件，不把编辑版当作原始条目。
type WorkerMigrationFile struct {
	Type, Path string
	IsEdited   bool
}

// WorkerMigrationAsset 保留原迁移主体读取的身份和全部文件，显式任务不排除软删除资产。
type WorkerMigrationAsset struct {
	ID, OwnerID string
	Files       []WorkerMigrationFile
}

// WorkerMigrationPerson 保留每个owner的人物版本及原thumbnailPath，不按人物组跨owner合并。
type WorkerMigrationPerson struct{ OwnerID, PersonGroupID, ThumbnailPath string }

// WorkerMigrationRecord 是原move_history恢复记录，独立于文件系统和后续路径提交。
type WorkerMigrationRecord struct{ ID, OldPath, NewPath string }

// WorkerMigrationPolicy 只投影原三种派生图片格式，不另维护默认值。
type WorkerMigrationPolicy struct{ Fullsize, Preview, Thumbnail string }

// WorkerMigrationConfig 在ctx下按cached读取共享配置，读取错误必须传播。
type WorkerMigrationConfig interface {
	WorkerMigrationPolicy(context.Context, bool) (WorkerMigrationPolicy, error)
}

// WorkerMigrationStore 负责原候选、日志和路径提交；每个步骤独立提交，不能用单事务掩盖恢复记录。
type WorkerMigrationStore interface {
	WorkerMigrationAssets(context.Context) iter.Seq2[string, error]
	WorkerMigrationPeople(context.Context) iter.Seq2[WorkerMigrationPerson, error]
	WorkerMigrationAsset(context.Context, string) (*WorkerMigrationAsset, error)
	WorkerMigrationPerson(context.Context, string, string) (*WorkerMigrationPerson, error)
	WorkerMigrationRecord(context.Context, string, string) (*WorkerMigrationRecord, error)
	CreateWorkerMigrationRecord(context.Context, string, string, string, string) (WorkerMigrationRecord, error)
	UpdateWorkerMigrationRecord(context.Context, string, string, string) (WorkerMigrationRecord, error)
	DeleteWorkerMigrationRecord(context.Context, string) error
	SaveWorkerMigrationAssetPath(context.Context, string, string, string) error
	SaveWorkerMigrationPersonPath(context.Context, string, string, string) error
}

// WorkerMigrationJobs 读取原active/waiting及批量投递，保留默认停用队列和原作业重试选项。
type WorkerMigrationJobs interface {
	WorkerMigrationJobCounts(context.Context) (active, waiting int64, err error)
	QueueWorkerMigrationAssets(context.Context, []string) error
	QueueWorkerMigrationPeople(context.Context, []WorkerMigrationPerson) error
}

// WorkerMigrationStat 是跟随链接后的原文件大小与时间；AccessTime必须来自实际stat，不能用修改时间代替。
type WorkerMigrationStat struct {
	Size                int64
	AccessTime, ModTime time.Time
}

// WorkerMigrationFiles 只执行明确的迁移请求；ctx取消停止新增工作，不递归删除非空目录。
type WorkerMigrationFiles interface {
	EnsureWorkerFolders(context.Context, string) error
	WorkerMigrationExists(context.Context, string) (bool, error)
	RenameWorkerFile(context.Context, string, string) error
	CopyWorkerFile(context.Context, string, string) error
	StatWorkerFile(context.Context, string) (WorkerMigrationStat, error)
	SetWorkerFileTimes(context.Context, string, time.Time, time.Time) error
	UnlinkWorkerFile(context.Context, string) error
	RemoveWorkerEmptyDirectories(context.Context, string) error
}

// WorkerMediaPaths 复用原StorageCore派生路径，路径身份保持旧文件夹和后缀，不随产品改名重写。
type WorkerMediaPaths interface {
	WorkerImagePath(id, owner, fileType, format string, edited bool) string
	WorkerEncodedVideoPath(id, owner string) string
	WorkerPersonThumbnailPath(group, owner string) string
	WorkerAndroidMotionPath(uuid, owner string) string
	WorkerMediaFolder(folder string) string
}
