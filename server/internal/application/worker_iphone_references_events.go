package application

import (
	"context"
	"encoding/json"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerJobSucceeded 在ctx下保留原引用队列JobSuccess监听准入；本方法本身不代表匹配/索引消费者已迁移。
// 仅实际成功的SmartSearch/AssetGenerateThumbnails读取data.id，入队仍由已有EnqueueAsset自行捕获失败。
func (s *WorkerMetadataIphoneEvents) WorkerJobSucceeded(ctx context.Context, job ports.QueuedJob, outcome domain.WorkerJobOutcome) error {
	if outcome != domain.WorkerJobSuccess || (job.Name != "SmartSearch" && job.Name != "AssetGenerateThumbnails") {
		return nil
	}
	var value struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(job.Data, &value); err != nil {
		return err
	}
	s.EnqueueAsset(ctx, value.ID)
	return nil
}
