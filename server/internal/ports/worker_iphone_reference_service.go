package ports

import (
	"context"
	"time"
)

// WorkerIphoneReferenceConfig 是原已启用备份环境；私有pin根与导入根的验证分别由文件及scope执行。
type WorkerIphoneReferenceConfig struct{ LibraryID, Root, HistoricalRoot, SnapshotRoot string }

// WorkerIphoneReferencePlan 仅由服务器只读评估构造，提交前仍重新核实所有文件与数据库状态。
type WorkerIphoneReferencePlan struct {
	VersionID       string `json:"versionId"`
	SourceID        string `json:"sourceId"`
	StagedPath      string `json:"stagedPath"`
	SourcePath      string `json:"sourcePath"`
	VersionChecksum string `json:"versionChecksum"`
	SourceChecksum  string `json:"sourceChecksum"`
	Image           string `json:"image"`
	Metadata        string `json:"metadata"`
}

// WorkerIphoneReferenceAssessment 保留原matched/unmatched/unsupported/conflict/unsafe分类和可选计划；未匹配不是清理授权。
type WorkerIphoneReferenceAssessment struct {
	ID     string                     `json:"id"`
	Status string                     `json:"status"`
	Plan   *WorkerIphoneReferencePlan `json:"plan,omitempty"`
	Reason string                     `json:"reason,omitempty"`
}

// WorkerIphoneReferenceIdentity 返回稳定逻辑版本和新同步游标，不创建替代客户端资产身份。
type WorkerIphoneReferenceIdentity struct {
	ID       string `json:"id"`
	UpdateID string `json:"updateId"`
}

// WorkerIphoneReferenceServiceAsset 是同一事务查询的最小完整安全状态，nil字节与空bytea必须保持区别。
type WorkerIphoneReferenceServiceAsset struct {
	ID                 string     `json:"id"`
	OwnerID            string     `json:"ownerId"`
	LibraryID          *string    `json:"libraryId"`
	Type               string     `json:"type"`
	OriginalPath       string     `json:"originalPath"`
	UpdateID           string     `json:"updateId"`
	StackID            *string    `json:"stackId"`
	BackupSourceID     *string    `json:"backupSourceId"`
	BackupOriginalPath *string    `json:"backupOriginalPath"`
	ContentChecksum    []byte     `json:"contentChecksum"`
	BackupChecksum     []byte     `json:"backupChecksum"`
	BackupMetadata     []byte     `json:"backupMetadata"`
	ClientChecksum     []byte     `json:"clientChecksum"`
	IsOffline          bool       `json:"isOffline"`
	IsExternal         bool       `json:"isExternal"`
	DeletedAt          *time.Time `json:"deletedAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
	FileCreatedAt      time.Time  `json:"fileCreatedAt"`
}

// WorkerIphoneReferenceLibrary 保留被删除库行，scope须明确拒绝deletedAt而不是静默换库。
type WorkerIphoneReferenceLibrary struct {
	ID          string     `json:"id"`
	OwnerID     string     `json:"ownerId"`
	ImportPaths []string   `json:"importPaths"`
	DeletedAt   *time.Time `json:"deletedAt"`
}

// WorkerIphoneReferenceScope 是当前库的实际归属和canonical根，不从客户端计划取得。
type WorkerIphoneReferenceScope struct {
	LibraryID, OwnerID, Root, HistoricalRoot string
	Imports                                  []string
}

// WorkerIphoneReferenceUpload 是可信上传源凭据；公开asset_metadata不能替代它。
type WorkerIphoneReferenceUpload struct {
	OriginalPath string `json:"originalPath"`
	Checksum     []byte `json:"checksum"`
}

// WorkerIphoneReferenceSnapshot 是真实私有保留文件的证据；签名描述pin自身，不代替内容摘要。
type WorkerIphoneReferenceSnapshot struct {
	Path, Signature, Checksum string
	Bytes                     int64
}

// WorkerIphoneReferenceSnapshotRecord 保留精确source/checksum键，不允许原键指向另一路径。
type WorkerIphoneReferenceSnapshotRecord struct {
	SourceID  string `json:"sourceId"`
	Checksum  []byte `json:"checksum"`
	Path      string `json:"path"`
	Signature string `json:"signature"`
}

// WorkerIphoneReferenceSnapshotInput 是同归属独立来源的完整pin登记，必须在同一事务重新锁行验证。
type WorkerIphoneReferenceSnapshotInput struct {
	SourceID, OwnerID, LibraryID, SourcePath, Path, Signature string
	Checksum                                                  []byte
}

// WorkerIphoneReferenceSession 保留手机用户归属和同步重置状态。
type WorkerIphoneReferenceSession struct {
	UserID             string `json:"userId"`
	IsPendingSyncReset bool   `json:"isPendingSyncReset"`
}

// WorkerIphoneReferenceCheckpoint 是已达到版本更新时间的原手机确认，Ack不在读取层擅自正规化。
type WorkerIphoneReferenceCheckpoint struct {
	Type string `json:"type"`
	Ack  string `json:"ack"`
}

// WorkerIphoneReferencePublication 限定原引用更新列，原checksum/用户身份/livePhotoVideoId等字段不能被此操作替换。
type WorkerIphoneReferencePublication struct {
	VersionID, SourceID, SourcePath, StagedPath, StackID string
	VersionChecksum, SourceChecksum, Metadata            []byte
}

// WorkerIphoneReferenceReadQueries 在当前连接读取原状态，调用方不能把锁外证据当成锁内最终授权。
type WorkerIphoneReferenceReadQueries interface {
	ReferenceAsset(context.Context, string) (*WorkerIphoneReferenceServiceAsset, error)
	ReferenceUpload(context.Context, string) (*WorkerIphoneReferenceUpload, error)
	ReferenceHasSidecar(context.Context, []string) (bool, error)
	ReferenceSnapshot(context.Context, string, []byte) (*WorkerIphoneReferenceSnapshotRecord, error)
}

// WorkerIphoneReferenceServiceStore 提供只读候选和原851事务回调；回调内所有查询必须使用传入tx。
type WorkerIphoneReferenceServiceStore interface {
	WorkerIphoneReferenceReadQueries
	ReferenceLibrary(context.Context, string) (*WorkerIphoneReferenceLibrary, error)
	ReferenceVersions(context.Context, WorkerIphoneReferenceScope, int, string, string) ([]WorkerIphoneReferenceServiceAsset, error)
	ReferenceImageCandidates(context.Context, WorkerIphoneReferenceScope, string, string) ([]WorkerIphoneReferenceServiceAsset, error)
	ReferenceNearbyCandidates(context.Context, WorkerIphoneReferenceScope, WorkerIphoneReferenceServiceAsset) ([]WorkerIphoneReferenceServiceAsset, error)
	ReferenceVisualCandidates(context.Context, WorkerIphoneReferenceScope, WorkerIphoneReferenceServiceAsset) ([]WorkerIphoneReferenceServiceAsset, error)
	WithWorkerIphoneReferenceTransaction(context.Context, func(WorkerIphoneReferenceServiceTx) error) error
}

// WorkerIphoneReferenceServiceTx 限定当前发布事务能力，先源后版本加行锁，pin记录和引用切换不得另借连接提交。
type WorkerIphoneReferenceServiceTx interface {
	WorkerIphoneReferenceReadQueries
	LockReferenceAsset(context.Context, string) (*WorkerIphoneReferenceServiceAsset, error)
	RecordReferenceSnapshot(context.Context, WorkerIphoneReferenceSnapshotInput) error
	CreateReferenceStack(context.Context, string, string) (string, error)
	AssignReferenceStack(context.Context, string, string) error
	PublishReference(context.Context, WorkerIphoneReferencePublication) (WorkerIphoneReferenceIdentity, []byte, error)
	ReferenceSession(context.Context, string) (*WorkerIphoneReferenceSession, error)
	ReferenceCheckpoints(context.Context, string, time.Time) ([]WorkerIphoneReferenceCheckpoint, error)
	ReferencePathUsed(context.Context, string) (bool, error)
	ReferenceSnapshotConsumers(context.Context, WorkerIphoneReferenceSnapshotRecord) (bool, error)
	DeleteReferenceRedundantSnapshot(context.Context, string, WorkerIphoneReferenceSnapshotRecord) error
	RestoreReference(context.Context, string, string, []byte) error
	ReferenceExifSize(context.Context, string, int64) error
}

// WorkerIphoneReferenceServiceFiles 只允许精确文件证据、不可变pin和单文件恢复/清理，不提供泛化目录删除。
// Create优先复核已有pin，不能因后来NAS源消失而使保留版本失效；Read不要求当前NAS源存在。
type WorkerIphoneReferenceServiceFiles interface {
	RealWorkerIphoneReferencePath(context.Context, string) (string, error)
	ReadPreparedWorkerIphoneReference(context.Context, string, string, string) ([]byte, error)
	CreateWorkerIphoneReferenceSnapshot(context.Context, string, string, string, string) (WorkerIphoneReferenceSnapshot, error)
	ReadWorkerIphoneReferenceSnapshot(context.Context, string, string, string) ([]byte, error)
	WorkerIphoneReferenceSignature(context.Context, string) (string, error)
	WorkerIphoneReferenceSignatureOrAbsent(context.Context, string) (*string, error)
	RestoreWorkerIphoneReferenceUpload(context.Context, string, string, []byte) (string, error)
	UnlinkWorkerIphoneReference(context.Context, string) error
	SyncWorkerIphoneReferenceDirectory(context.Context, string) error
	ReadWorkerIphoneReferenceFallback(context.Context, string) ([]byte, error)
}
