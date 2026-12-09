package ports

import (
	"context"
	"encoding/json"
)

// WorkerIphoneFingerprintCandidate 是原候选的不可变乐观快照，UpdateID保持完整UUID，不转换为时间戳。
type WorkerIphoneFingerprintCandidate struct{ ID, OriginalPath, UpdateID string }

// WorkerIphoneFingerprintStat 保留原stat的字节、毫秒mtime和inode，跟随已登记外部路径的符号链接。
type WorkerIphoneFingerprintStat struct {
	Size    int64
	MtimeMS float64
	Inode   uint64
	Regular bool
}

// WorkerIphoneFingerprintProgress 按原BullMQ对象记账；CurrentAssetID只在读取/失败时出现，成功后删除。
type WorkerIphoneFingerprintProgress struct {
	Completed      int    `json:"completed"`
	Bytes          int64  `json:"bytes"`
	CurrentAssetID string `json:"currentAssetId,omitempty"`
	Reason         string `json:"reason,omitempty"`
	ErrorCode      string `json:"errorCode,omitempty"`
}

// WorkerIphoneFingerprintStore 借用真实数据库；原852控制锁与统计复用已验证API控制面。
type WorkerIphoneFingerprintStore interface {
	IphonePreparationStore
	WorkerIphoneFingerprintCandidates(context.Context, string, int) ([]WorkerIphoneFingerprintCandidate, error)
	PublishWorkerIphoneFingerprint(context.Context, string, WorkerIphoneFingerprintCandidate, []byte) (bool, error)
}

// WorkerIphoneFingerprintFiles 只读原片，调用方须按before/hash/after检查稳定性，再条件发布摘要。
type WorkerIphoneFingerprintFiles interface {
	StatWorkerIphoneFingerprint(context.Context, string) (WorkerIphoneFingerprintStat, error)
	HashWorkerIphoneFingerprint(context.Context, string) ([]byte, error)
}

// WorkerIphoneFingerprintJob 对应真实持久作业；更新进度失败须传播，不伪造完成或吞掉部分成功。
type WorkerIphoneFingerprintJob interface {
	WorkerIphoneFingerprintData() json.RawMessage
	UpdateWorkerIphoneFingerprintProgress(context.Context, WorkerIphoneFingerprintProgress) error
}
