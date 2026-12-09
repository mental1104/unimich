package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/ports"
)

var _ ports.PersonCleanupStore = (*IdentityStore)(nil)

// WorkerPeopleWithoutFaces 在 ctx 下保留原 join/filter/having 条件及重复组，不读取或删除文件。
func (s *IdentityStore) WorkerPeopleWithoutFaces(ctx context.Context) ([]string, error) {
	groups, err := s.queries.WorkerPeopleWithoutFaces(ctx)
	return groups, workerStoreFailure(err)
}

// DeleteWorkerPersonVersions 删除 groups 的全部 owner 版本并投影精确文件登记；空输入直接结束。
// ctx 取消后不继续当前数据库语句，错误不吞掉，先前独立提交的批次保持原状态。
func (s *IdentityStore) DeleteWorkerPersonVersions(ctx context.Context, groups []string) ([]ports.WorkerPersonThumbnail, error) {
	result := []ports.WorkerPersonThumbnail{}
	if len(groups) == 0 {
		return result, nil
	}
	rows, err := s.queries.DeleteWorkerPersonVersions(ctx, groups)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	for _, row := range rows {
		result = append(result, ports.WorkerPersonThumbnail{OwnerID: row.OwnerId, GroupID: row.PersonGroupId, Path: row.ThumbnailPath})
	}
	return result, nil
}

// DeleteWorkerEmptyPersonGroups 在 ctx 下单语句删除无人物版本的组，返回删除行数或原 PG 消息。
func (s *IdentityStore) DeleteWorkerEmptyPersonGroups(ctx context.Context) (int64, error) {
	n, err := s.queries.DeleteWorkerEmptyPersonGroups(ctx)
	return n, workerStoreFailure(err)
}

// DeleteWorkerOrphanedClusterGroups 在 ctx 下清理无用户引用的聚类，不扩大为清除软删除用户引用。
func (s *IdentityStore) DeleteWorkerOrphanedClusterGroups(ctx context.Context) (int64, error) {
	n, err := s.queries.DeleteWorkerOrphanedClusterGroups(ctx)
	return n, workerStoreFailure(err)
}
