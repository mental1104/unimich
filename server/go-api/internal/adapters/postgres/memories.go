package postgres

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// MemoryAccess 在 ctx 下检查 userID/id 的 owner 与软删除状态。
func (s *MediaStore) MemoryAccess(ctx context.Context, userID, id string) (bool, error) {
	return s.q.MemoryOwnerAccess(ctx, sqlcgen.MemoryOwnerAccessParams{ID: id, OwnerId: userID})
}

// Memory 在 ctx 下读取 id 的裸元数据及可见资产；searchMode 保留原列表与详情过滤差异。
func (s *MediaStore) Memory(ctx context.Context, id string, searchMode bool) (domain.Memory, error) {
	row, e := s.q.MemoryByID(ctx, id)
	if e != nil {
		return domain.Memory{}, databaseError(e)
	}
	var data domain.MemoryData
	if e = json.Unmarshal(row.Data, &data); e != nil {
		return domain.Memory{}, e
	}
	result := domain.Memory{ID: row.ID, OwnerID: row.OwnerId, Type: row.Type, Data: data, Saved: row.IsSaved, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, MemoryAt: row.MemoryAt, DeletedAt: row.DeletedAt, SeenAt: row.SeenAt, ShowAt: row.ShowAt, HideAt: row.HideAt, Assets: []domain.MemoryAsset{}}
	rows, e := s.q.MemoryAssets(ctx, sqlcgen.MemoryAssetsParams{MemoryID: id, SearchMode: searchMode})
	if e != nil {
		return result, e
	}
	for _, a := range rows {
		result.Assets = append(result.Assets, domain.MemoryAsset{Asset: assetReadModel(a.Asset), CreatedText: a.CreatedText, UpdatedText: a.UpdatedText, FileCreatedText: a.FileCreatedText, FileModifiedText: a.FileModifiedText, LocalText: a.LocalText})
	}
	return result, nil
}

// MemoryIDs 在 ctx 下为 userID 执行 query，分页发生在空成员过滤之前。
func (s *MediaStore) MemoryIDs(ctx context.Context, userID string, q domain.MemoryQuery) ([]string, error) {
	return s.q.SearchMemoryIDs(ctx, sqlcgen.SearchMemoryIDsParams{UserID: userID, Trashed: q.Trashed, Saved: q.Saved, Kind: q.Type, ForDate: q.For, Upcoming: q.Upcoming, LocalNow: q.LocalNow, ID: q.ID, SortOrder: q.Order, PageNumber: q.Page, PageSize: q.Size})
}

// MemoryStatistics 在 ctx 下为 userID/query 统计原记录数，不加载媒体或应用分页。
func (s *MediaStore) MemoryStatistics(ctx context.Context, userID string, q domain.MemoryQuery) (int64, error) {
	return s.q.MemoryStatistics(ctx, sqlcgen.MemoryStatisticsParams{UserID: userID, Trashed: q.Trashed, Saved: q.Saved, Kind: q.Type, ForDate: q.For, Upcoming: q.Upcoming, LocalNow: q.LocalNow})
}

// CreateMemory 在 ctx 下事务保存 userID/input；成员插入失败会回滚新回忆，提交后再读取。
func (s *MediaStore) CreateMemory(ctx context.Context, userID string, input domain.MemoryCreate) (domain.Memory, error) {
	data, e := json.Marshal(input.Data)
	if e != nil {
		return domain.Memory{}, e
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return domain.Memory{}, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	id, e := q.InsertMemory(ctx, sqlcgen.InsertMemoryParams{UserID: userID, Kind: input.Type, Data: data, Saved: input.Saved, MemoryAt: input.MemoryAt, SeenAt: input.SeenAt, ShowAt: input.ShowAt, HideAt: input.HideAt})
	if e != nil {
		return domain.Memory{}, e
	}
	if len(input.AssetIDs) > 0 {
		if e = q.AddMemoryAssetIDs(ctx, sqlcgen.AddMemoryAssetIDsParams{MemoryID: id, Ids: input.AssetIDs}); e != nil {
			return domain.Memory{}, e
		}
	}
	if e = tx.Commit(ctx); e != nil {
		return domain.Memory{}, e
	}
	return s.Memory(ctx, id, false)
}

// UpdateMemory 在 ctx 下为 id 写 patch，再按源加载详情；不增加隐式事务。
func (s *MediaStore) UpdateMemory(ctx context.Context, id string, p domain.MemoryPatch) (domain.Memory, error) {
	if e := s.q.UpdateMemory(ctx, sqlcgen.UpdateMemoryParams{ID: id, Saved: p.Saved, MemoryAt: p.MemoryAt, SeenAt: p.SeenAt}); e != nil {
		return domain.Memory{}, e
	}
	return s.Memory(ctx, id, false)
}

// DeleteMemory 在 ctx 下删除精确 id，原 schema 负责成员级联及审计。
func (s *MediaStore) DeleteMemory(ctx context.Context, id string) error {
	return s.q.DeleteMemory(ctx, id)
}

// MemoryAssetIDs 在 ctx 下读取 id 中的 ids，空输入无需访问数据库。
func (s *MediaStore) MemoryAssetIDs(ctx context.Context, id string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	return s.q.MemoryAssetIDs(ctx, sqlcgen.MemoryAssetIDsParams{MemoriesId: id, Column2: ids})
}

// ChangeMemoryAssets 在 ctx 下为 id 增删 ids；仅非空成功写入后触碰父记录，保留独立阶段错误。
func (s *MediaStore) ChangeMemoryAssets(ctx context.Context, id string, ids []string, add bool) error {
	if len(ids) == 0 {
		return nil
	}
	var e error
	if add {
		e = s.q.AddMemoryAssetIDs(ctx, sqlcgen.AddMemoryAssetIDsParams{MemoryID: id, Ids: ids})
	} else {
		e = s.q.RemoveMemoryAssetIDs(ctx, sqlcgen.RemoveMemoryAssetIDsParams{MemoriesId: id, Column2: ids})
	}
	if e != nil {
		return e
	}
	return s.q.TouchMemory(ctx, id)
}
