package domain

import (
	"encoding/json"
	"time"
)

// FutoJobRecord 是原任务持久化记录；Data/LogPath/Sequence 只供执行器使用，不直接编码进公开 DTO。
type FutoJobRecord struct {
	Public   FutoJobStatus
	Data     json.RawMessage
	LogPath  string
	Sequence *int64
	QueuedAt time.Time
	Start    *time.Time
}

// FutoJobSummary 保留原 backup/restore/prune 三种 summary 字段；指针表示真实存在，零计数仍输出。
type FutoJobSummary struct {
	Type                string  `json:"type"`
	FilesNew            *int64  `json:"filesNew,omitempty"`
	FilesChanged        *int64  `json:"filesChanged,omitempty"`
	TotalFilesProcessed *int64  `json:"totalFilesProcessed,omitempty"`
	TotalBytesProcessed *int64  `json:"totalBytesProcessed,omitempty"`
	SnapshotID          *string `json:"snapshotId,omitempty"`
	FilesRestored       *int64  `json:"filesRestored,omitempty"`
	FilesSkipped        *int64  `json:"filesSkipped,omitempty"`
	BytesRestored       *int64  `json:"bytesRestored,omitempty"`
	Kept                *int64  `json:"kept,omitempty"`
	Removed             *int64  `json:"removed,omitempty"`
}

// FutoJobOutcome 保存真实日志汇总，不以进度或命令受理替代命令终态。
type FutoJobOutcome struct {
	Errors  []string            `json:"errors"`
	Summary *FutoJobSummary     `json:"summary,omitempty"`
	Support *FutoSupportOutcome `json:"support,omitempty"`
}

// FutoJobProgress 是实际工具状态事件的公开投影，估算时间缺失时省略。
type FutoJobProgress struct {
	PercentDone    *float64 `json:"percentDone"`
	Scanning       bool     `json:"scanning"`
	EstimatedEndAt *string  `json:"estimatedEndAt,omitempty"`
	BytesDone      *int64   `json:"bytesDone,omitempty"`
	TotalBytes     *int64   `json:"totalBytes,omitempty"`
	CurrentFiles   []string `json:"currentFiles"`
}

// FutoResticParameters 只在执行器和工具适配器间传递原派生密码；禁止记录 Password 或序列化本对象。
type FutoResticParameters struct {
	Endpoint, Password string
	Placement          FutoPlacement
}

// FutoRestoreOptions 是原恢复 DTO；nil 表示未提供，显式空 target/include 保留给原工具裁定，不改写路径。
type FutoRestoreOptions struct {
	Target  *string   `json:"target,omitempty"`
	Include *[]string `json:"include,omitempty"`
}

// FutoRestorePointOptions 保留原恢复点 DTO；nil 与显式空字符串/数组不同，不允许普通 restore 的 target 字段。
type FutoRestorePointOptions struct {
	YuccaConfig *string   `json:"yuccaConfig,omitempty"`
	Include     *[]string `json:"include,omitempty"`
}

// FutoResticBackupOptions 保存真实命令选项，Parent 缺失时由原按 paths 分组机制选取。
type FutoResticBackupOptions struct {
	Paths, Tags []string
	Parent      *string
	TotalKnown  bool
}

// FutoMetricPatch 对原统计做局部更新；nil 字段不覆盖已保存统计。
type FutoMetricPatch struct {
	Size       *int64
	LastBackup *time.Time
	Status     *string
	Duration   *int32
}

// FutoResticExit 保留真实工具退出码，3 表示源数据读取警告；不把命令参数或秘密放入错误文本。
type FutoResticExit struct{ Code int }

// FutoWarnings 对应原 TaskWarningsError；保留实际内部错误，执行器逐项写日志，状态为 warn 而非 complete。
type FutoWarnings struct{ Items []error }

// Error 返回原聚合消息，不序列化数据库凭据或进程环境。
func (e *FutoWarnings) Error() string { return "Task finished with warnings" }

// Unwrap 暴露实际内部错误供类型判断；切片由创建该结果的任务拥有。
func (e *FutoWarnings) Unwrap() []error { return e.Items }

// Error 提供固定诊断，真实工具事件由独立日志记录。
func (e *FutoResticExit) Error() string { return "Restic command failed" }
