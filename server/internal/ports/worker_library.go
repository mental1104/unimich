package ports

import (
	"context"
	"encoding/json"
	"iter"
	"time"
)

// WorkerLibrary 是8个后台任务的真实库快照；DeletedAt区别待删库，路径和规则不在读取时自动规范化。
type WorkerLibrary struct {
	ID, OwnerID                    string
	ImportPaths, ExclusionPatterns []string
	DeletedAt                      *time.Time
}

// WorkerLibraryAsset 是原getForSyncAssets的未分身资产，FileModifiedMS保留JS Date的毫秒比较语义。
type WorkerLibraryAsset struct {
	ID, OriginalPath, Status string
	LibraryID                *string
	IsOffline                bool
	FileModifiedMS           float64
	ContentChecksum          []byte
}

type LibraryWatchAsset struct {
	ID, Path, Signature string
	Checksum            []byte
}

// WorkerLibraryStat 保存原Stats需要的字段；MtimeMS有亚毫秒精度，DateMS用于原Date.valueOf和导入时间。
type WorkerLibraryStat struct {
	Signature                           string
	Size                                int64
	MtimeMS, DateMS                     float64
	IsDirectory, IsFile, IsSymbolicLink bool
}

// WorkerLibraryImport 是文件准备后的发布输入；所有磁盘读取必须在851发布事务之前结束。
type WorkerLibraryImport struct {
	OwnerID, LibraryID, OriginalPath, OriginalFileName, Type string
	Checksum, ContentChecksum                                []byte
	ModifiedAt                                               time.Time
}

// WorkerLibraryPublication 保留新建、指纹更新与已存在路径三类ID，present用于重试补发原SidecarCheck。
type WorkerLibraryPublication struct{ Created, Updated, Present []string }

// WorkerLibraryPatch 表示原分组UPDATE；不带字段与显式清空deletedAt/contentChecksum必须区分。
type WorkerLibraryPatch struct {
	Offline            *bool
	SetDeletedAt       bool
	DeletedAt          *time.Time
	SetContentChecksum bool
	ContentChecksum    []byte
	UpdatedAt          *time.Time
}

// WorkerLibraryStore 只访问原库/资产/元数据，保留发布与状态各自的事务和独立提交，不操作原片。
type WorkerLibraryStore interface {
	WorkerLibraryWatchAssets(context.Context, string, []string) ([]LibraryWatchAsset, error)
	WorkerLibrary(context.Context, string) (*WorkerLibrary, error)
	WorkerLibraries(context.Context, bool) ([]WorkerLibrary, error)
	WorkerDeletedLibraries(context.Context) ([]WorkerLibrary, error)
	WorkerLibraryAssetIDs(context.Context, string) iter.Seq2[string, error]
	WorkerLibraryAssetCount(context.Context, string) (int64, error)
	WorkerLibrarySyncAssets(context.Context, []string) ([]WorkerLibraryAsset, error)
	WorkerLibraryPathAsset(context.Context, string, string) (*WorkerLibraryAsset, error)
	WorkerLibraryDirectoryAssets(context.Context, string, []string, *string) ([]string, error)
	FilterWorkerLibraryNewPaths(context.Context, string, []string) ([]string, error)
	PublishWorkerLibraryAssets(context.Context, []WorkerLibraryImport, bool) (WorkerLibraryPublication, error)
	PatchWorkerLibraryAssets(context.Context, []string, WorkerLibraryPatch) error
	SetWorkerLibraryAssetChecksum(context.Context, string, []byte) error
	MarkWorkerLibraryDeleted(context.Context, string, time.Time) error
	DeleteWorkerLibrary(context.Context, string) error
	RemoveWorkerLibraryAsset(context.Context, string) error
	RefreshWorkerLibrary(context.Context, string, time.Time) error
	OfflineWorkerLibraryOutsideScope(context.Context, string, func(string) (bool, error), time.Time) (int64, error)
	WorkerLibraryContentHashes(context.Context, []string) (map[string]json.RawMessage, error)
	SaveWorkerLibraryContentHash(context.Context, string, json.RawMessage) error
	QueueWorkerMetadataTasks(context.Context, []string, bool, time.Time) ([]string, error)
	FailWorkerMetadataTask(context.Context, string, error) error
}

// WorkerLibraryFiles 只读外部原片；stat/lstat/realpath的区别由调用方原路径决定，不把权限错误统一当缺失。
type WorkerLibraryFiles interface {
	LibraryFilesystem
	StatWorkerLibrary(context.Context, string, bool, bool) (WorkerLibraryStat, error)
	RealWorkerLibraryPath(context.Context, string) (string, error)
	HashWorkerLibrary(context.Context, string) ([]byte, error)
	WalkWorkerLibrary(context.Context, []string, []string, int) iter.Seq2[[]string, error]
}

// WorkerLibraryMatcher 执行原picomatch规则；dot=true只用于目录监听，普通库匹配仍保留旧前缀语义。
type WorkerLibraryMatcher interface {
	MatchWorkerLibrary(context.Context, string, []string, bool) (bool, error)
}

// WorkerLibraryDirectoryScope 是增量目录任务；root必须属于当前注册范围，再检查canonical目录，不能替换成整库离线扫描。
type WorkerLibraryDirectoryScope struct {
	Root        string   `json:"root"`
	Directories []string `json:"directories"`
}

// WorkerLibraryJob 保留原8个任务payload；进度只用于日志，ForceRefresh/FromDirectoryWatch不通过HTTP扩展。
type WorkerLibraryJob struct {
	ID                 string                       `json:"id,omitempty"`
	LibraryID          string                       `json:"libraryId,omitempty"`
	Paths              []string                     `json:"paths,omitempty"`
	AssetIDs           []string                     `json:"assetIds,omitempty"`
	ImportPaths        []string                     `json:"importPaths,omitempty"`
	ExclusionPatterns  []string                     `json:"exclusionPatterns,omitempty"`
	DirectoryWatch     *WorkerLibraryDirectoryScope `json:"directoryWatch,omitempty"`
	FromDirectoryWatch bool                         `json:"fromDirectoryWatch,omitempty"`
	ForceRefresh       bool                         `json:"forceRefresh,omitempty"`
	ProgressCounter    int                          `json:"progressCounter,omitempty"`
	TotalAssets        int                          `json:"totalAssets,omitempty"`
}

// WorkerLibraryDispatch 限制为本批实际派发的原任务，Data由业务构造，不接受任意队列名。
type WorkerLibraryDispatch struct {
	Name string
	Data WorkerLibraryJob
}

// WorkerLibraryJobs 保留原queue/queueAll的边界；Metadata与Sidecar派发复用已经迁移的真实入口。
type WorkerLibraryJobs interface {
	ReportLibrarySources(context.Context, string, []string) error
	QueueWorkerLibrary(context.Context, []WorkerLibraryDispatch) error
	QueueWorkerLibraryAssetDeletes(context.Context, []string) error
	QueueWorkerLibrarySidecars(context.Context, []string) error
	QueueWorkerLibraryMetadata(context.Context, []string) error
}

// WorkerLibraryEvents 对应原不带file的AssetCreate：用户usage无写入，工作流候选仍按原批次派发。
type WorkerLibraryEvents interface {
	WorkerLibraryAssetCreated(context.Context, string, string) error
}

// WorkerLibraryWorkflowStore/Jobs 对应AssetCreate唯一有副作用的原监听者，包含disabled工作流候选。
type WorkerLibraryWorkflowStore interface {
	WorkflowTriggerIDs(context.Context, string, string) ([]string, error)
}
type WorkerLibraryWorkflowJobs interface {
	QueueWorkerLibraryWorkflows(context.Context, []string, string) error
}

// WorkerLibraryOptions 是原不可变环境设置；FingerprintScanDisabled默认false，避免误将默认开启的目标库指纹停用。
type WorkerLibraryOptions struct {
	FingerprintScanDisabled                                  bool
	ContentHashIndex, ContentHashPublish, ManualScanOnly     bool
	DirectoryRoot, DirectoryRootsSetting, DirectoryStateRoot string
}

// WorkerLibraryWatchChange 是原directory watcher已观察事件，关闭时未确认批次必须保留journal供恢复。
type WorkerLibraryWatchChange struct{ Paths, Directories []string }

// WorkerLibraryWatcher 拥有一次监听的inode/计时器；Close停止接收并等待自有在途回调退出，不清空真实队列。
type WorkerLibraryWatcher interface{ Close() error }

// WorkerLibraryWatchFactory 注册原普通watch或目录增量watch，submit只确认真实Redis生产成功，失败保留事件重试。
type WorkerLibraryWatchFactory interface {
	WatchWorkerLibrary(context.Context, WorkerLibrary, func(context.Context, string, bool) error) (WorkerLibraryWatcher, error)
	WatchWorkerLibraryDirectories(context.Context, string, []string, string, bool, func(context.Context, WorkerLibraryWatchChange) error) (WorkerLibraryWatcher, error)
}
