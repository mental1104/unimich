package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"time"
)

// WorkerTimelineAsset 是原 freeze 左连 EXIF 快照；身份字段只读，发布只修改 contentChecksum 与日期。
type WorkerTimelineAsset struct {
	MobileCreated                                               *time.Time
	SharedDate, Initial, MissingExif                            bool
	ID, Type, OriginalPath, OriginalFileName, ChecksumAlgorithm string
	DeletedAt                                                   *time.Time
	IsOffline, IsExternal                                       bool
	BackupChecksum, BackupMetadata, ContentChecksum             []byte
	BackupSourceID                                              *string
	CreatedAt, FileCreatedAt, LocalDateTime                     time.Time
	DateTimeOriginal                                            *time.Time
	TimeZone, Make, Model                                       *string
	LockedProperties                                            []string
}

// WorkerTimelineDate 保留原 provenance JSON，包括扩展字段与 null/缺失差异，不能将估定日期提升为真实拍摄证据。
type WorkerTimelineDate map[string]any

// WorkerTimelinePlan 是原 v1 prepared 恢复协议，字段名保持可跨 TS/Go 读取。
type WorkerTimelinePlan struct {
	Shared         map[string]string `json:"shared,omitempty"`
	Stage          string            `json:"stage"`
	Backup         string            `json:"backup"`
	BeforeChecksum string            `json:"beforeChecksum"`
	AfterChecksum  string            `json:"afterChecksum"`
	Signature      string            `json:"signature"`
	Image          string            `json:"image"`
	AfterSize      int64             `json:"afterSize"`
}

// WorkerTimelineSaved 保留原两份 JSONB 文档，不吞损坏记录或未知字段。
type WorkerTimelineSaved struct{ Record, Manual json.RawMessage }

// WorkerTimelineStore 提供原冻结事务及发布锁；publish 在已验证并锁定的事务中执行，不能提前替换原片。
type WorkerTimelineStore interface {
	WorkerTaskLedger
	StartTimelineTask(context.Context, string) (bool, error)
	FinishTimelineDisplayDate(context.Context, string, string) (bool, error)
	WorkerTimelineAsset(context.Context, string) (*WorkerTimelineAsset, error)
	SaveTimelineNotice(context.Context, string, []string) error
	WorkerTimelineSaved(context.Context, string) (WorkerTimelineSaved, error)
	WorkerTimelineSidecar(context.Context, string) (*string, error)
	WorkerTimelineGroup(context.Context, WorkerTimelineAsset, WorkerTimelineDate) (map[string]string, bool, error)
	LockWorkerTimelineDate(context.Context, WorkerTimelineAsset, WorkerTimelineDate, json.RawMessage) error
	SaveWorkerTimelineRecord(context.Context, string, json.RawMessage) error
	ConfirmWorkerTimelineGroup(context.Context, WorkerTimelineAsset, WorkerTimelineDate, map[string]string, func() (string, error)) error
	PublishWorkerTimelineDate(context.Context, WorkerTimelineAsset, WorkerTimelineDate, WorkerTimelinePlan, json.RawMessage, json.RawMessage, func() error, func() (string, error)) error
}

// WorkerTimelineFiles 提供严格元数据及安全文件操作；所有路径只来自已读取的资产/验证后的恢复记录。
type WorkerTimelineFiles interface {
	VideoOriginalDate(context.Context, string, string) (bool, error)
	QuickOriginalDate(context.Context, string) string
	ReadWorkerTimelineTags(context.Context, string, bool) (map[string]any, error)
	RestoreWorkerMetadataOriginal(context.Context, string, []byte) (string, func() error, error)
	WorkerTimelineSignature(context.Context, string) (string, error)
	WorkerTimelineChecksum(context.Context, string) (string, error)
	PrepareWorkerTimelineFile(context.Context, string, string, WorkerTimelineDate, string) (WorkerTimelinePlan, error)
	PublishWorkerTimelineFile(context.Context, string, string) error
	RemoveWorkerTimelineStage(context.Context, string) error
}

// WorkerTimelineControl 只借用原独立队列控制，业务不恢复暂停或清理管理员历史。
type WorkerTimelineControl interface {
	Control(context.Context) (domain.TimelineDateControl, error)
}
