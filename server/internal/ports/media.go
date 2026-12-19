package ports

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"time"
)

// MediaFiles 定义流式写入与失败回收；实现只允许在配置媒体根目录内操作。
type MediaFiles interface {
	// Stage 将 reader 写入 ownerID 的新随机路径，extension/typeName 来自已验证类型，name 只作原始显示名。
	Stage(ctx context.Context, ownerID, name, extension, typeName string, reader io.Reader) (domain.StagedMedia, error)
	// Discard 只撤销本请求的 file；调用者不能传入既有资产文件，ctx 控制操作开始。
	Discard(ctx context.Context, file domain.StagedMedia) error
	// SetTimes 将新 file 的 mtime 设为 modified，atime 使用当前时间，不改动文件内容。
	SetTimes(ctx context.Context, file domain.StagedMedia, modified time.Time) error
}

// MediaStore 定义上传事务与任务账本，不负责文件 I/O 或伪造任务完成。
type MediaStore interface {
	// BackupUploadTarget 在ctx下校验配置库存在/归属，非所有者返回nil，配置错误不得悄悄降级为普通上传。
	BackupUploadTarget(ctx context.Context, userID string) (*domain.BackupUploadTarget, error)
	// WithBackupUploadLock 持有原851跨进程锁完成action及清理，与原库扫描协调发布。
	WithBackupUploadLock(ctx context.Context, action func() error) error
	// BackupPathReserved 查询owner/library下pathChecksum是否已被任何记录占用，包含离线和软删。
	BackupPathReserved(ctx context.Context, userID, libraryID string, pathChecksum []byte) (bool, error)
	// CaptureBackupUpload 在行锁事务中确认新资产身份并写可信来源/可选快照证据。
	CaptureBackupUpload(ctx context.Context, userID, id string, input domain.MediaCreate, capture domain.BackupUploadCapture) error
	// RemoveFailedBackupUpload 仅撤销本请求已创建的id/owner外部资产，不删除原有资源或发布文件。
	RemoveFailedBackupUpload(ctx context.Context, userID, id string) error
	// BackupUploadGate 在ctx下读取原配置库的所有权/暂停规则；未配置或非所有者不阻止普通上传。
	BackupUploadGate(ctx context.Context, userID string) (domain.BackupUploadGate, error)
	// AttachSharedUpload 将已创建/接收后判重的id加入link，album返回需刷新成员，个人分享返回nil。
	AttachSharedUpload(ctx context.Context, link domain.SharedLink, id string) ([]string, error)
	// MutableAssetIDs 按原owner/PIN规则确认userID对ids的更新权限，不以相簿成员或管理员代替。
	MutableAssetIDs(ctx context.Context, userID string, ids []string, elevated bool) ([]string, error)
	// MutationState 读取id的关联前类型/可见性，缺失返回ErrNotFound。
	MutationState(ctx context.Context, id string) (domain.AssetMutationState, error)
	// PatchAssetFields 在ctx下只对userID拥有的ids应用patch，用于关联前隐藏时间线视频。
	PatchAssetFields(ctx context.Context, userID string, ids []string, patch domain.AssetFieldsPatch) (int64, error)
	// SharedAssetAccess 返回分享linkID实际允许访问的ids；上传关联还必须与owner权限求交集。
	SharedAssetAccess(ctx context.Context, linkID string, ids []string) ([]string, error)
	// BulkUploadChecks 在 ctx 下按 userID 与 checksums 读取上传/已配置备份指纹，保留原查询顺序。
	BulkUploadChecks(ctx context.Context, userID string, checksums [][]byte) ([]domain.UploadMatch, error)
	// UploadDuplicate 在 ctx 下按 userID 和 hash 查普通上传范围，缺失为 ErrNotFound。
	UploadDuplicate(ctx context.Context, userID string, hash []byte) (string, error)
	// CreateMedia 在 ctx 下持久化 userID 的 input、EXIF 大小、metadata、配额用量及 queued 账本，返回新 ID。
	CreateMedia(ctx context.Context, userID string, input domain.MediaCreate) (string, error)
	// FailMediaDispatch 在 ctx 下记录 id 的入队失败，供后续恢复，不把错误吞成成功。
	FailMediaDispatch(ctx context.Context, id string) error
}

// UploadFiles 扩展普通暂存文件端口；外部发布必须使用服务器配置的已验证目标并持原851锁。
type UploadFiles interface {
	MediaFiles
	// ResolveBackupTarget 在ctx下解析target的root/imports，验证实际归属和历史根不重叠，返回副本。
	ResolveBackupTarget(ctx context.Context, target domain.BackupUploadTarget) (domain.BackupUploadTarget, error)
	// PublishBackup 在ctx下从input暂存文件独占发布，reserved检查候选路径指纹；仅成功新文件进入返回值。
	PublishBackup(ctx context.Context, target domain.BackupUploadTarget, input domain.MediaCreate, reserved func([]byte) (bool, error)) (domain.BackupPublication, error)
	// CaptureBackupUpload 在ctx下校验已发布input的完整SHA-1/稳定性，固定id的可信恢复/快照，失败不伪造证据。
	CaptureBackupUpload(ctx context.Context, target domain.BackupUploadTarget, id string, input domain.MediaCreate) (domain.BackupUploadCapture, error)
	// UndoBackupPublication 在ctx下精确回收本请求publication的新文件；不删除其他候选路径。
	UndoBackupPublication(ctx context.Context, publication domain.BackupPublication) error
}

// MediaEvents 只发送上传关联的原隐藏/相簿刷新通知，不承担worker上传完成事件。
type MediaEvents interface {
	// AssetHidden 在ctx下向userID通知id已隐藏。
	AssetHidden(ctx context.Context, userID, id string) error
	// AlbumChanged 在ctx下向实际userIDs通知albumID已更新。
	AlbumChanged(ctx context.Context, albumID string, userIDs []string) error
}

// MetadataJobs 与原 worker 使用相同队列和 jobId/优先级，生命周期由装配层管理。
type MetadataJobs interface {
	// ExtractMetadata 在 ctx 下投递 id 的上传任务，assetType 决定原优先级；返回队列任务 ID。
	ExtractMetadata(ctx context.Context, id, assetType string) (string, error)
}

// ErrMediaDuplicate 仅表示普通上传的账号与内容唯一键冲突，其他数据库冲突必须原样报错。
var ErrMediaDuplicate = errors.New("media checksum already exists")

// AssetReadStore 定义只读资产查询与资源权限，不把管理员权限当全局媒体访问许可。
type AssetReadStore interface {
	AssetCaptions(ctx context.Context, id string) ([]domain.SpeechMatch, error)
	// CanReadMedia 在 ctx 下检查 userID 对 id 的 owner/album/partner 范围，elevated 只影响 owner 的锁定资产。
	CanReadMedia(ctx context.Context, userID, id string, elevated bool) (bool, error)
	// AssetDetail 在 ctx 下加载 id；viewerID 控制人物命名版本，tasks 控制账本加载，调用者必须已鉴权。
	AssetDetail(ctx context.Context, id, viewerID string, tasks bool) (domain.AssetDetail, error)
	// AssetFile 在 ctx 下为 id 选择 kind 的文件，edited 决定原实现的编辑版本优先顺序。
	AssetFile(ctx context.Context, id, kind string, edited bool) (domain.AssetFileSelection, error)
}

// MediaReader 只读打开媒体根目录或精确登记的外部媒体；应用必须先完成资源权限检查，不允许通过读取触发写入。
type MediaReader interface {
	// OpenMedia 在 ctx 下打开 path，返回调用方必须关闭的可定位流及实际文件信息。
	OpenMedia(ctx context.Context, path string) (io.ReadSeekCloser, domain.MediaFileStat, error)
}

// RecoveredMediaReader 在已鉴权路径上重建原手机版本；流关闭时清理请求专属临时文件，永不修改源文件。
type RecoveredMediaReader interface {
	MediaReader
	// OpenRecoveredMedia 在ctx下读取path和只读recipe；返回流/实际stat/格式扩展名，失败不留下临时文件。
	OpenRecoveredMedia(ctx context.Context, path string, recipe []byte) (io.ReadSeekCloser, domain.MediaFileStat, string, error)
}
