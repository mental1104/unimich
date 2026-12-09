package ports

import (
	"context"
	"encoding/json"
)

// WorkerIphoneReferenceImage 是原严格稳定读取的完整证据；Image不是视觉近似分数，Checksum为完整SHA-1。
type WorkerIphoneReferenceImage struct {
	Checksum, Image, Metadata, Signature string
	Size                                 int64
}

// WorkerIphoneReferenceImageReader 仅读取调用方已验证归属的实际文件，任何警告或读取变化都拒绝返回证据。
type WorkerIphoneReferenceImageReader interface {
	ReadWorkerIphoneReferenceImage(context.Context, string) (WorkerIphoneReferenceImage, error)
}

// WorkerIphoneReferenceStat 是原lstat的只读投影，纳秒签名保留整数精度，不转换为浮点时间。
type WorkerIphoneReferenceStat struct {
	Signature string
	Size      int64
	Regular   bool
}

// WorkerIphoneReferenceImageFiles 提供原严格读取的lstat/realpath/readFile三个操作，以保持实际读取顺序。
type WorkerIphoneReferenceImageFiles interface {
	LstatWorkerIphoneReferenceImage(context.Context, string) (WorkerIphoneReferenceStat, error)
	RealpathWorkerIphoneReferenceImage(context.Context, string) (string, error)
	ReadWorkerIphoneReferenceFile(context.Context, string) ([]byte, error)
	ReadWorkerIphoneReferenceHeader(context.Context, string) ([]byte, error)
}

// WorkerIphoneReferenceJob 保存原稳定版本负载；generation仅match存在，NaN沿JS JSON表示为null。
type WorkerIphoneReferenceJob struct {
	Action            string          `json:"action"`
	ID                string          `json:"id"`
	UpdateID          string          `json:"updateId"`
	HasEmbedding      *bool           `json:"hasEmbedding,omitempty"`
	Generation        json.RawMessage `json:"generation,omitempty"`
	Signature         string          `json:"signature,omitempty"`
	FormatCapability  *int            `json:"formatCapability,omitempty"`
	CleanupCapability *int            `json:"cleanupCapability,omitempty"`
}

// WorkerIphoneReferenceOutcome 只保存原安全状态，不将路径、内容哈希或恢复资料写入队列结果。
type WorkerIphoneReferenceOutcome struct {
	Status string `json:"status"`
}

// WorkerIphoneReferenceSourceCandidate 是原有界源页的乐观快照和既有缓存，不授权文件删除。
type WorkerIphoneReferenceSourceCandidate struct {
	ID, UpdateID, OriginalPath      string
	ContentChecksum, CachedChecksum []byte
	CachedSignature                 *string
}

// WorkerIphoneReferenceAsset 是协调器执行前及行锁内重核字段；nil bytea与空bytea保持不同。
type WorkerIphoneReferenceAsset struct {
	ID, OwnerID, UpdateID, Type, OriginalPath string
	LibraryID, BackupSourceID                 *string
	ContentChecksum, BackupChecksum           []byte
	IsExternal, IsOffline, Deleted            bool
	ImportPaths                               []string
}

// WorkerIphoneReferenceFingerprint 是原严格索引，不把视觉向量或近似相似度作为恢复证明。
type WorkerIphoneReferenceFingerprint struct {
	AssetID, ImageFingerprint, Signature, Format string
	FileChecksum                                 []byte
}

// WorkerIphoneReferenceIndexPublication 将真实读取证据限定到行锁内核对的路径及完整版本。
type WorkerIphoneReferenceIndexPublication struct {
	AssetID, OriginalPath, UpdateID, ImageFingerprint, Signature, Format string
	FileChecksum                                                         []byte
}

// WorkerIphoneReferencesStore 提供原巡检/索引独立SQL边界；严格引用发布/清理由专属ReferenceService负责。
type WorkerIphoneReferencesStore interface {
	WorkerMetadataEventStore
	WorkerIphoneReferenceMatchPage(context.Context, string, string, string, string, int) ([]WorkerMetadataReferenceCandidate, error)
	WorkerIphoneReferenceLibraryOwner(context.Context, string) (string, error)
	WorkerIphoneReferenceSourcePage(context.Context, string, string, string, string, int, bool) ([]WorkerIphoneReferenceSourceCandidate, error)
	WorkerIphoneReferenceSessionAck(context.Context, string) (*string, error)
	WorkerIphoneReferenceCleanupPage(context.Context, string, string, string, string, string, string, int) ([]WorkerMetadataReferenceCandidate, error)
	WorkerIphoneReferenceAsset(context.Context, string, string, bool) (*WorkerIphoneReferenceAsset, error)
	WorkerIphoneReferenceHasDependents(context.Context, string) (bool, error)
	WorkerIphoneReferenceHasUpload(context.Context, string) (bool, error)
	WorkerIphoneReferenceFingerprint(context.Context, string) (*WorkerIphoneReferenceFingerprint, error)
	PublishWorkerIphoneReferenceFingerprint(context.Context, WorkerIphoneReferenceIndexPublication) error
	UpdateWorkerIphoneReferenceContent(context.Context, WorkerIphoneReferenceAsset, []byte, func() (string, error), string) error
	WorkerIphoneReferenceRecoveredMetadata(context.Context, string) (string, bool, error)
	HasWorkerIphoneRedundantSnapshot(context.Context, string, string) (bool, error)
}

// WorkerIphoneReferenceActions 复用完整安全业务，不以协调器的候选选择替代匹配/恢复证明。
type WorkerIphoneReferenceActions interface {
	AssessAsset(context.Context, string) (*WorkerIphoneReferenceAssessment, error)
	Prepare(context.Context, WorkerIphoneReferencePlan) (WorkerIphoneReferenceIdentity, error)
	Cleanup(context.Context, string, string) (string, error)
}

// WorkerIphoneReferenceQueue 保留原400准入、代次、保留作业和真实消费者，停止时不清空队列。
type WorkerIphoneReferenceQueue interface {
	WorkerMetadataReferenceJobs
	WorkerIphoneReferencePaused(context.Context) (bool, error)
	WorkerIphoneReferencePending(context.Context) (int64, error)
	QueueWorkerIphoneReferences(context.Context, []WorkerIphoneReferenceJob) (int, error)
	AdvanceWorkerIphoneReferenceGeneration(context.Context) error
	StartWorkerIphoneReferences(context.Context, func(context.Context, WorkerIphoneReferenceJob) (WorkerIphoneReferenceOutcome, error)) error
	Close() error
}

// WorkerIphoneReferenceUnsupportedImage 标识有效但未支持的编码；队列将其保留为unsupported，不当作普通失败重试。
type WorkerIphoneReferenceUnsupportedImage struct{ Cause error }

// Error 返回原统一诊断，不暴露私人路径或元数据。
func (e *WorkerIphoneReferenceUnsupportedImage) Error() string {
	return "Unsupported backup reference image"
}

// Unwrap 保留底层结构拒绝原因供本地日志核查，业务状态只依据明确错误类型。
func (e *WorkerIphoneReferenceUnsupportedImage) Unwrap() error { return e.Cause }
