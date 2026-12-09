package ports

import (
	"context"
	"encoding/json"
)

// WorkerIphoneSourceRefreshResult 是原源复核结果；空RecoveredAssetID表示未创建版本，来源/引用身份不由调用方重写。
type WorkerIphoneSourceRefreshResult struct {
	SourceID           string `json:"sourceId"`
	Status             string `json:"status"`
	Checksum           string `json:"checksum"`
	Signature          string `json:"signature"`
	RestoredReferences int    `json:"restoredReferences"`
	RetainedReferences int    `json:"retainedReferences"`
	InvalidReferences  int    `json:"invalidReferences"`
	ImageFingerprint   string `json:"imageFingerprint"`
	RecoveredAssetID   string `json:"recoveredAssetId,omitempty"`
}

// WorkerIphoneSourceRefresher 是协调器调用的唯一源刷新入口，不暴露路径或数据库事务句柄。
type WorkerIphoneSourceRefresher interface {
	RefreshWorkerIphoneReferenceSource(context.Context, string) (WorkerIphoneSourceRefreshResult, error)
}

// WorkerIphoneSourceOrigin 保留可信上传账本完整恢复证据；nil/空bytea不能混淆，RecoveredAssetID即使已删资产也必须保留。
type WorkerIphoneSourceOrigin struct {
	OriginalPath       string
	Checksum, Recovery []byte
	Snapshot           json.RawMessage
	RecoveredAssetID   *string
}

// WorkerIphoneSourceRecoveredAsset 仅由原可信snapshot和新建私有文件构造，原上传checksum保持在contentChecksum而非替换路径身份。
type WorkerIphoneSourceRecoveredAsset struct {
	ID, OwnerID, LibraryID, Path string
	Checksum                     []byte
	Snapshot                     json.RawMessage
}

// WorkerIphoneSourceRefreshQueries 必须绑定当前pool或同一事务，不能在持锁分支另借连接读取授权状态。
type WorkerIphoneSourceRefreshQueries interface {
	SourceRefreshLibrary(context.Context, string) (*WorkerIphoneReferenceLibrary, error)
	SourceRefreshAsset(context.Context, string) (*WorkerIphoneReferenceServiceAsset, error)
}

// WorkerIphoneSourceRefreshStore 提供锁外只读状态及原851事务；拒绝把文件读取/ExifTool等待放在开始事务前的锁内。
type WorkerIphoneSourceRefreshStore interface {
	WorkerIphoneSourceRefreshQueries
	WithWorkerIphoneSourceRefreshTransaction(context.Context, func(WorkerIphoneSourceRefreshTx) error) error
}

// WorkerIphoneSourceRefreshTx 保留源行优先、引用按ID锁定、proof-GUC发布和逐项验证的完整安全边界。
type WorkerIphoneSourceRefreshTx interface {
	WorkerIphoneSourceRefreshQueries
	LockSourceRefreshAsset(context.Context, string) (*WorkerIphoneReferenceServiceAsset, error)
	SourceRefreshUpload(context.Context, string) (*WorkerIphoneSourceOrigin, error)
	SourceRefreshSnapshot(context.Context, string, []byte) (*WorkerIphoneReferenceSnapshotRecord, error)
	SourceRefreshVersions(context.Context, string) ([]WorkerIphoneReferenceServiceAsset, error)
	InsertSourceRefreshSnapshot(context.Context, WorkerIphoneReferenceSnapshotRecord) error
	CreateSourceRefreshRecoveredAsset(context.Context, WorkerIphoneSourceRecoveredAsset) error
	MarkSourceRefreshRecovered(context.Context, string, string) error
	PublishSourceRefreshChecksum(context.Context, string, []byte, []string) error
	PublishSourceRefreshProved(context.Context, string, string, string, []byte) error
	SetSourceRefreshOffline(context.Context, string, string, bool) error
	RecheckSourceRefreshRetained(context.Context, []string) ([]WorkerIphoneReferenceServiceAsset, error)
}

// WorkerIphoneSourceRefreshFiles 复用已共享的纯pin能力，补源刷新专属读错误边界和0700/0600原上传恢复文件。
type WorkerIphoneSourceRefreshFiles interface {
	RealWorkerIphoneReferencePath(context.Context, string) (string, error)
	CreateWorkerIphoneReferenceSnapshot(context.Context, string, string, string, string) (WorkerIphoneReferenceSnapshot, error)
	ReadWorkerIphoneReferenceSnapshot(context.Context, string, string, string) ([]byte, error)
	ReadPreparedWorkerIphoneSource(context.Context, string, WorkerIphoneReferenceImage) ([]byte, error)
	WorkerIphoneSourceSignature(context.Context, string) (string, error)
	CreateWorkerIphoneSourceVersion(context.Context, string, []byte) (id, path string, err error)
	UnlinkWorkerIphoneSourceVersion(context.Context, string) error
}

// WorkerIphoneSourceCommitUncertain 表示事务提交结果无法确认；只能保留新恢复文件，不能猜测回滚后删掉可能已登记的原版本。
type WorkerIphoneSourceCommitUncertain struct{ Cause error }

// Error 沿用原错误文本，安全标记只供本地文件清理判断，不改变公共失败原因。
func (e *WorkerIphoneSourceCommitUncertain) Error() string { return e.Cause.Error() }

// Unwrap 保留数据库/网络/取消根因，供角色停止及日志处理；不隐藏提交状态未知。
func (e *WorkerIphoneSourceCommitUncertain) Unwrap() error { return e.Cause }
