package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"time"
)

// photoEditVersionModel 将原数据库row逐字段映射为领域值，保留可空父版本、编辑器和提交时间。
func photoEditVersionModel(row sqlcgen.ForkPhotoEditVersion) domain.PhotoEditVersion {
	return domain.PhotoEditVersion{ID: row.ID, OwnerID: row.OwnerId, AssetID: row.AssetId, AssetName: row.AssetName, ParentID: row.ParentId, Kind: row.Kind, Editor: row.Editor, Filename: row.Filename, Extension: row.Extension, Note: row.Note, State: row.State, CommittedAt: row.CommittedAt, CreatedAt: row.CreatedAt}
}

// PhotoEditProjects 在ctx下返回ownerID仍可见的源照片及最后版本时间，查询不检查工作台磁盘。
func (s *MediaStore) PhotoEditProjects(ctx context.Context, ownerID string) ([]domain.PhotoEditProject, error) {
	rows, e := s.q.PhotoEditProjects(ctx, ownerID)
	result := make([]domain.PhotoEditProject, 0, len(rows))
	for _, row := range rows {
		result = append(result, domain.PhotoEditProject{AssetID: row.AssetId, AssetName: row.AssetName, UpdatedAt: row.UpdatedAt})
	}
	return result, e
}

// PhotoEditVersions 在ctx下按原创建时间/UUID顺序读取ownerID/assetID，空结果不编码为null。
func (s *MediaStore) PhotoEditVersions(ctx context.Context, ownerID, assetID string) ([]domain.PhotoEditVersion, error) {
	rows, e := s.q.PhotoEditVersions(ctx, sqlcgen.PhotoEditVersionsParams{OwnerId: ownerID, AssetId: assetID})
	result := make([]domain.PhotoEditVersion, 0, len(rows))
	for _, row := range rows {
		result = append(result, photoEditVersionModel(row))
	}
	return result, e
}

// PhotoEditVersion 在ctx下精确读取ownerID/assetID/id；只将无行转为端口ErrNotFound。
func (s *MediaStore) PhotoEditVersion(ctx context.Context, ownerID, assetID, id string) (domain.PhotoEditVersion, error) {
	row, e := s.q.PhotoEditVersion(ctx, sqlcgen.PhotoEditVersionParams{OwnerId: ownerID, AssetId: assetID, ID: id})
	return photoEditVersionModel(row), databaseError(e)
}

// CreatePhotoEditVersion 在ctx下插入已授权input元数据；状态与创建时间由原表默认值决定。
func (s *MediaStore) CreatePhotoEditVersion(ctx context.Context, input domain.PhotoEditVersion) (domain.PhotoEditVersion, error) {
	row, e := s.q.CreatePhotoEditVersion(ctx, sqlcgen.CreatePhotoEditVersionParams{ID: input.ID, OwnerId: input.OwnerID, AssetId: input.AssetID, AssetName: input.AssetName, ParentId: input.ParentID, Kind: input.Kind, Editor: input.Editor, Filename: input.Filename, Extension: input.Extension, Note: input.Note})
	return photoEditVersionModel(row), databaseError(e)
}

// SetPhotoEditVersionState 在ctx下保存已授权id的state；非法状态由原数据库CHECK拒绝。
func (s *MediaStore) SetPhotoEditVersionState(ctx context.Context, id, state string) (domain.PhotoEditVersion, error) {
	row, e := s.q.SetPhotoEditVersionState(ctx, sqlcgen.SetPhotoEditVersionStateParams{ID: id, State: state})
	return photoEditVersionModel(row), databaseError(e)
}

// CommitPhotoEditVersion 在ctx下为已成功提交的id保存at；不触碰图库文件或叠放关系。
func (s *MediaStore) CommitPhotoEditVersion(ctx context.Context, id string, at time.Time) (domain.PhotoEditVersion, error) {
	row, e := s.q.CommitPhotoEditVersion(ctx, sqlcgen.CommitPhotoEditVersionParams{ID: id, CommittedAt: &at})
	return photoEditVersionModel(row), databaseError(e)
}

var _ ports.PhotoEditStore = (*MediaStore)(nil)
