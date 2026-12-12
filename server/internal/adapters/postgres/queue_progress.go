package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// MetadataQueueProgress 在 ctx 下读取实际元数据和流水线账本；pending 与已入库/备份暂存路径在一个 SQL 快照内排重。
// 与原服务一致，元数据总计和流水线是两个独立查询，不把它们伪装成同一个事务快照。
func (s *MediaStore) MetadataQueueProgress(ctx context.Context, pending []domain.LibraryImportPath) (domain.MetadataProgress, error) {
	counts, err := s.q.QueueMetadataCounts(ctx)
	if err != nil {
		return domain.MetadataProgress{}, err
	}
	args := sqlcgen.QueuePipelineProgressParams{LibraryIds: make([]string, 0, len(pending)), Paths: make([]string, 0, len(pending))}
	for _, item := range pending {
		args.LibraryIds = append(args.LibraryIds, item.LibraryID)
		args.Paths = append(args.Paths, item.Path)
	}
	rows, err := s.q.QueuePipelineProgress(ctx, args)
	if err != nil {
		return domain.MetadataProgress{}, err
	}
	pipeline := make(map[string]domain.PipelineStage, 8)
	for _, name := range []string{"library", "thumbnailGeneration", "smartSearch", "faceDetection", "ocr", "duplicateDetection", "nikonPairing", "facialRecognition"} {
		unit := "assets"
		if name == "facialRecognition" {
			unit = "faces"
		}
		pipeline[name] = domain.PipelineStage{Unit: unit}
	}
	for _, row := range rows {
		pipeline[row.Name] = domain.PipelineStage{Skipped: row.Skipped, Total: row.Total, Completed: row.Completed, Blocked: row.Blocked, Failed: row.Failed, Queued: row.Queued, Running: row.Running, NotStarted: row.NotStarted, Unit: row.Unit}
	}
	return domain.MetadataProgress{Total: counts.Total, Completed: counts.Completed, Queued: counts.Queued, Running: counts.Running, Failed: counts.Failed, Skipped: counts.Skipped, NotStarted: counts.NotStarted, Pipeline: pipeline}, nil
}

// ExternalQueueHashProgress 在 ctx 下按原 metadata 键存在性读取 total/indexed；不读媒体内容或写入指纹。
func (s *MediaStore) ExternalQueueHashProgress(ctx context.Context) (domain.ExternalHashProgress, error) {
	row, err := s.q.QueueExternalHashCounts(ctx)
	return domain.ExternalHashProgress{Total: row.Total, Indexed: row.Indexed}, err
}
