package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"sync"
	"time"
)

// ManualJobs 管理原手动任务及队列读写边界；数据库进度为只读端口，周期调度仍按原职责单独迁移。
type ManualJobs struct {
	pauses           ports.QueuePauseController
	producer         ports.ManualJobProducer
	progress         ports.QueueProgressReader
	hashIndexEnabled bool
	hashMu           sync.Mutex
	hashExpires      time.Time
	hashCached       domain.ExternalHashProgress
}

// NewManualJobs 为 producer/progress/pauses 创建应用用例；hashIndexEnabled 控制原外部指纹进度字段，不启动扫描或定时任务。
func NewManualJobs(producer ports.ManualJobProducer, progress ports.QueueProgressReader, hashIndexEnabled bool, pauses ports.QueuePauseController) *ManualJobs {
	return &ManualJobs{pauses: pauses, producer: producer, progress: progress, hashIndexEnabled: hashIndexEnabled}
}

// ManualJobSpec 按 name 返回原 asJobItem 映射；未知名称返回 false，不接受任意 handler 名称。
func ManualJobSpec(name string) (domain.ManualJob, bool) {
	job := domain.ManualJob{Queue: "backgroundTask"}
	switch name {
	case "person-cleanup":
		job.Name = "PersonCleanup"
	case "tag-cleanup":
		job.Name = "TagCleanup"
	case "user-cleanup":
		job.Name = "UserDeleteCheck"
	case "memory-cleanup":
		job.Name = "MemoryCleanup"
	case "memory-create":
		job.Name = "MemoryGenerate"
	case "backup-database":
		job.Name = "DatabaseBackup"
		job.Queue = "backupDatabase"
	case "integrity-missing-files", "integrity-missing-files-refresh":
		job.Name = "IntegrityMissingFilesQueueAll"
		job.Queue = "integrityCheck"
		job.Data.RefreshOnly = name == "integrity-missing-files-refresh"
	case "integrity-untracked-files", "integrity-untracked-files-refresh":
		job.Name = "IntegrityUntrackedFilesQueueAll"
		job.Queue = "integrityCheck"
		job.Data.RefreshOnly = name == "integrity-untracked-files-refresh"
	case "integrity-checksum-mismatch", "integrity-checksum-mismatch-refresh":
		job.Name = "IntegrityChecksumFiles"
		job.Queue = "integrityCheck"
		job.Data.RefreshOnly = name == "integrity-checksum-mismatch-refresh"
	case "integrity-missing-files-delete-all":
		job.Name = "IntegrityDeleteReportType"
		job.Queue = "integrityCheck"
		job.Data.ReportType = "missing_file"
	case "integrity-untracked-files-delete-all":
		job.Name = "IntegrityDeleteReportType"
		job.Queue = "integrityCheck"
		job.Data.ReportType = "untracked_file"
	case "integrity-checksum-mismatch-delete-all":
		job.Name = "IntegrityDeleteReportType"
		job.Queue = "integrityCheck"
		job.Data.ReportType = "checksum_mismatch"
	default:
		return domain.ManualJob{}, false
	}
	return job, true
}

// Create 在 ctx 下将 name 的原负载投递生产者；返回时只有入队完成，不能推断实际执行终态。
func (s *ManualJobs) Create(ctx context.Context, name string) error {
	job, ok := ManualJobSpec(name)
	if !ok {
		return fault(domain.Invalid, "Invalid job name")
	}
	_, e := s.producer.EnqueueManual(ctx, job)
	return e
}
