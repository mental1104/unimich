package application

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// PersonCleanup 保留先删人物版本/派生图、再空组、再孤立聚类的业务顺序；不自行清理资产或原片。
type PersonCleanup struct {
	store ports.PersonCleanupStore
	files ports.PersonFiles
}

// NewPersonCleanup 借用 store 和派生图 files；连接及文件根目录的生命周期由 worker 装配层管理。
func NewPersonCleanup(store ports.PersonCleanupStore, files ports.PersonFiles) *PersonCleanup {
	return &PersonCleanup{store: store, files: files}
}

// cleanupParallel 对 count 个独立操作全部启动并等待，返回最先观察的错误；失败不取消其他已开始操作。
// operation 接收索引且必须自行遵守调用者 ctx；等待所有清理完成后才允许释放 worker 租约。
func cleanupParallel(count int, operation func(int) error) error {
	var pending sync.WaitGroup
	failures := make(chan error, 1)
	for index := 0; index < count; index++ {
		pending.Add(1)
		go func() {
			defer pending.Done()
			if err := operation(index); err != nil {
				select {
				case failures <- err:
				default:
				}
			}
		}()
	}
	pending.Wait()
	select {
	case err := <-failures:
		return err
	default:
		return nil
	}
}

// HandleWorkerJob 在 ctx 下清理原 PersonCleanup；未知任务拒绝，任一阶段失败不继续后续阶段。
// 保留原 65500 参数分批和跨批并发、共享版本及独立提交；成功返回原 success 状态。
func (s *PersonCleanup) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" || job.Name != "PersonCleanup" {
		return "", errors.New("unsupported person cleanup job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	groups, err := s.store.WorkerPeopleWithoutFaces(ctx)
	if err != nil {
		return "", err
	}
	const chunkSize = 65500
	err = cleanupParallel((len(groups)+chunkSize-1)/chunkSize, func(index int) error {
		start, end := index*chunkSize, (index+1)*chunkSize
		if end > len(groups) {
			end = len(groups)
		}
		people, err := s.store.DeleteWorkerPersonVersions(ctx, groups[start:end])
		if err != nil {
			return err
		}
		return cleanupParallel(len(people), func(index int) error {
			person := people[index]
			return s.files.RemovePersonThumbnail(ctx, person.OwnerID, person.GroupID, person.Path)
		})
	})
	if err != nil {
		return "", err
	}
	personGroups, err := s.store.DeleteWorkerEmptyPersonGroups(ctx)
	if err != nil {
		return "", err
	}
	clusterGroups, err := s.store.DeleteWorkerOrphanedClusterGroups(ctx)
	if err != nil {
		return "", err
	}
	slog.Debug("Deleted empty person groups and orphaned cluster groups", "person_groups", personGroups, "cluster_groups", clusterGroups)
	return domain.WorkerJobSuccess, nil
}
