package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// LegacyQueueCommand 保留旧 name/command 的控制顺序，force 为可选标志，缺失和显式 false 的线负载不同。
// ctx 取消/失败可中断后续阶段；已经成功的 Redis 写入不会回滚，原行为同样没有跨系统事务。
func (s *ManualJobs) LegacyQueueCommand(ctx context.Context, name, command string, force *bool) (domain.QueueLegacyStatus, error) {
	if !domain.ValidQueueName(name) {
		return domain.QueueLegacyStatus{}, fault(domain.Invalid, "Invalid queue name")
	}
	if (command == "start" || command == "resume") && (name == "videoConversion" || name == "storageTemplateMigration" || name == "migration") {
		return domain.QueueLegacyStatus{}, fault(domain.Invalid, "Queue is disabled: "+name)
	}
	var err error
	switch command {
	case "start":
		active, e := s.producer.QueueIsActive(ctx, name)
		if e != nil {
			return domain.QueueLegacyStatus{}, e
		}
		if active {
			return domain.QueueLegacyStatus{}, fault(domain.Invalid, "Job is already running")
		}
		wire := ""
		switch name {
		case "smartSearch":
			wire = "SmartSearchQueueAll"
		case "duplicateDetection":
			wire = "AssetDetectDuplicatesQueueAll"
		case "metadataExtraction":
			wire = "AssetExtractMetadataQueueAll"
		case "sidecar":
			wire = "SidecarQueueAll"
		case "thumbnailGeneration":
			wire = "AssetGenerateThumbnailsQueueAll"
		case "faceDetection":
			wire = "AssetDetectFacesQueueAll"
		case "facialRecognition":
			wire = "FacialRecognitionQueueAll"
		case "library":
			wire = "LibraryScanQueueAll"
		case "backupDatabase":
			wire = "DatabaseBackup"
		case "ocr":
			wire = "OcrQueueAll"
		default:
			return domain.QueueLegacyStatus{}, fault(domain.Invalid, "Invalid job name: "+name)
		}
		_, err = s.producer.EnqueueManual(ctx, domain.ManualJob{Queue: name, Name: wire, Data: domain.ManualJobData{Force: force}})
	case "pause":
		err = s.pauses.PauseQueue(ctx, name, true)
	case "resume":
		err = s.pauses.ResumeQueue(ctx, name)
	case "empty":
		err = s.producer.EmptyQueueJobs(ctx, name, false)
	case "clear-failed":
		err = s.producer.ClearFailedQueue(ctx, name)
	default:
		return domain.QueueLegacyStatus{}, fault(domain.Invalid, "Invalid queue command")
	}
	if err != nil {
		return domain.QueueLegacyStatus{}, err
	}
	state, err := s.QueueStatus(ctx, name)
	if err != nil {
		return domain.QueueLegacyStatus{}, err
	}
	return domain.QueueLegacyStatus{QueueStatus: domain.QueueLegacyFlags{IsPaused: state.IsPaused, IsActive: state.Statistics.Active > 0}, JobCounts: state.Statistics}, nil
}
