package ports

import (
	"context"
	"iter"
	"time"
)

// WorkerStorageTemplateAsset 是原inner EXIF/sidecar查询快照，不以模板迁移改写资产身份或校验算法。
type WorkerStorageTemplateAsset struct {
	ID, OwnerID, Type, OriginalPath, OriginalFileName  string
	IsExternal                                         bool
	Checksum                                           []byte
	FileSize                                           *float64
	FileCreatedAt                                      time.Time
	LivePhotoVideoID, TimeZone, Make, Model, LensModel *string
	Files                                              []WorkerMigrationFile
}

// WorkerStorageTemplatePolicy 只借用共享配置投影，Template由原配置事件编译，HashVerification用于原片EXDEV验证。
type WorkerStorageTemplatePolicy struct {
	Enabled, HashVerification bool
	Template                  string
}

// WorkerStorageTemplateConfig 在ctx下读取原withCache:true配置；错误传播，不新建角色私有默认值。
type WorkerStorageTemplateConfig interface {
	WorkerStorageTemplatePolicy(context.Context) (WorkerStorageTemplatePolicy, error)
}

// WorkerStorageTemplateAlbum 保留首个可访问相簿，日期由单独的原metadata查询加载。
type WorkerStorageTemplateAlbum struct{ ID, Name string }

// WorkerStorageTemplateRenderInput 使用原stillPhoto的日期/相机/相簿，filename/ext已在Go路径边界处理。
type WorkerStorageTemplateRenderInput struct {
	Asset                        WorkerStorageTemplateAsset
	Filename, Extension          string
	AlbumName                    *string
	AlbumStartDate, AlbumEndDate *time.Time
}

// WorkerStorageTemplateRenderer 保留原配置编译与完整Handlebars渲染，JS只承担第三方模板语言，不能读文件或SQL。
type WorkerStorageTemplateRenderer interface {
	ConfigureWorkerStorageTemplate(context.Context, string) error
	ValidateWorkerStorageTemplate(context.Context, string) error
	WorkerStorageTemplateNeedsAlbum() (bool, bool)
	RenderWorkerStorageTemplate(context.Context, WorkerStorageTemplateRenderInput) (string, error)
}

// WorkerStorageTemplateStore 管理原420锁、候选与独立恢复日志/路径提交；所有ctx取消停止数据库操作。
type WorkerStorageTemplateStore interface {
	WithWorkerStorageTemplateLock(context.Context, func() error) error
	WorkerStorageTemplateAsset(context.Context, string, bool) (*WorkerStorageTemplateAsset, error)
	WorkerStorageTemplateAssets(context.Context) iter.Seq2[WorkerStorageTemplateAsset, error]
	WorkerStorageTemplateUserLabel(context.Context, string) (*string, error)
	WorkerStorageTemplateUserLabels(context.Context) (map[string]*string, error)
	WorkerStorageTemplateAlbum(context.Context, string, string) (*WorkerStorageTemplateAlbum, error)
	WorkerStorageTemplateAlbumDates(context.Context, string) (*time.Time, *time.Time, error)
	CleanWorkerStorageTemplateHistory(context.Context) error
	CleanWorkerStorageTemplateHistorySingle(context.Context, string) error
	WorkerMigrationRecord(context.Context, string, string) (*WorkerMigrationRecord, error)
	CreateWorkerMigrationRecord(context.Context, string, string, string, string) (WorkerMigrationRecord, error)
	UpdateWorkerMigrationRecord(context.Context, string, string, string) (WorkerMigrationRecord, error)
	DeleteWorkerMigrationRecord(context.Context, string) error
	SaveWorkerStorageTemplatePath(context.Context, string, string, string) error
}

// WorkerStorageTemplateFiles 复用已对照的真实FS原语，增加原片SHA1；不能在此直接修改数据库或删除已有原片。
type WorkerStorageTemplateFiles interface {
	EnsureWorkerFolders(context.Context, string) error
	WorkerMigrationExists(context.Context, string) (bool, error)
	RenameWorkerFile(context.Context, string, string) error
	CopyWorkerFile(context.Context, string, string) error
	StatWorkerFile(context.Context, string) (WorkerMigrationStat, error)
	SetWorkerFileTimes(context.Context, string, time.Time, time.Time) error
	UnlinkWorkerFile(context.Context, string) error
	RemoveWorkerEmptyDirectories(context.Context, string) error
	HashWorkerStorageTemplateFile(context.Context, string) ([]byte, error)
}
