package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerLibraryAssetEvents 执行原无file的AssetCreate监听：User无usage写入，Workflow候选查询和一次addBulk仍真实执行。
type WorkerLibraryAssetEvents struct {
	store ports.WorkerLibraryWorkflowStore
	jobs  ports.WorkerLibraryWorkflowJobs
}

// NewWorkerLibraryAssetEvents 借用真实store/jobs，不执行工作流插件，不创建连接或发布其他事件。
func NewWorkerLibraryAssetEvents(store ports.WorkerLibraryWorkflowStore, jobs ports.WorkerLibraryWorkflowJobs) *WorkerLibraryAssetEvents {
	return &WorkerLibraryAssetEvents{store, jobs}
}

// WorkerLibraryAssetCreated 在ctx下按owner/id读取原AssetCreate候选并批量派发，失败传播给已提交的导入任务。
func (s *WorkerLibraryAssetEvents) WorkerLibraryAssetCreated(ctx context.Context, owner, id string) error {
	ids, err := s.store.WorkflowTriggerIDs(ctx, owner, "AssetCreate")
	if err != nil {
		return err
	}
	return s.jobs.QueueWorkerLibraryWorkflows(ctx, ids, id)
}

var _ ports.WorkerLibraryEvents = (*WorkerLibraryAssetEvents)(nil)
