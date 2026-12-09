package postgres

import (
	"context"
	"encoding/json"

	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerMetadataPersonNames 在ctx取消前查询owner的全部命名人物（含隐藏）；空结果返回空切片。
func (s *IdentityStore) WorkerMetadataPersonNames(ctx context.Context, owner string) ([]ports.WorkerMetadataPersonName, error) {
	rows, err := s.queries.WorkerMetadataPersonNames(ctx, owner)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	result := make([]ports.WorkerMetadataPersonName, 0, len(rows))
	for _, row := range rows {
		result = append(result, ports.WorkerMetadataPersonName{PersonGroupID: row.PersonGroupId, Name: row.Name})
	}
	return result, nil
}

// CreateWorkerMetadataGroups 在ctx下单独提交items的人物组，空批次不执行SQL；错误保持原提交边界。
func (s *IdentityStore) CreateWorkerMetadataGroups(ctx context.Context, items []ports.WorkerMetadataMissingPerson) error {
	if len(items) == 0 {
		return nil
	}
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return workerStoreFailure(s.queries.CreateWorkerMetadataGroups(ctx, data))
}

// CreateWorkerMetadataPeople 在ctx下独立插入items的人物版本；失败不回滚先前已创建的人物组。
func (s *IdentityStore) CreateWorkerMetadataPeople(ctx context.Context, items []ports.WorkerMetadataMissingPerson) error {
	if len(items) == 0 {
		return nil
	}
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return workerStoreFailure(s.queries.CreateWorkerMetadataPeople(ctx, data))
}

// RefreshWorkerMetadataFaces 在ctx下先插入added再删除remove，单条SQL原子提交；两批皆空时不触发语句级触发器。
// 数值使用调用方保存的驱动文本，非法整数由PG按原语义拒绝，不能在Go内静默截断。
func (s *IdentityStore) RefreshWorkerMetadataFaces(ctx context.Context, added []ports.WorkerMetadataImportedFace, remove []string) error {
	if len(added) == 0 {
		if len(remove) == 0 {
			return nil
		}
		return workerStoreFailure(s.queries.RemoveWorkerMetadataFaces(ctx, remove))
	}
	data, err := json.Marshal(added)
	if err != nil {
		return err
	}
	if len(remove) == 0 {
		return workerStoreFailure(s.queries.AddWorkerMetadataFaces(ctx, data))
	}
	return workerStoreFailure(s.queries.RefreshWorkerMetadataFaces(ctx, sqlcgen.RefreshWorkerMetadataFacesParams{Faces: data, RemoveIds: remove}))
}

// UpdateWorkerMetadataPersonFaces 在ctx下按items独立upsert封面引用，空批次无副作用；此前人物和脸不随失败回滚。
func (s *IdentityStore) UpdateWorkerMetadataPersonFaces(ctx context.Context, items []ports.WorkerMetadataPersonFace) error {
	if len(items) == 0 {
		return nil
	}
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return workerStoreFailure(s.queries.UpdateWorkerMetadataPersonFaces(ctx, data))
}

var _ ports.WorkerMetadataFaceStore = (*IdentityStore)(nil)
