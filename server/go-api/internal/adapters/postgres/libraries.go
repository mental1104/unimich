package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// libraryModel 将 row 映射为无凭据领域对象，列表缺省保持非 nil。
func libraryModel(row sqlcgen.Library) domain.Library {
	return domain.Library{ID: row.ID, OwnerID: row.OwnerId, Name: row.Name, ImportPaths: row.ImportPaths, ExclusionPatterns: row.ExclusionPatterns, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, RefreshedAt: row.RefreshedAt}
}

// Libraries 在 ctx 下保留原有效库排序，不加载完整资产列表。
func (s *MediaStore) Libraries(ctx context.Context) ([]domain.Library, error) {
	rows, e := s.q.Libraries(ctx)
	if e != nil {
		return nil, e
	}
	result := make([]domain.Library, 0, len(rows))
	for _, row := range rows {
		result = append(result, libraryModel(row))
	}
	return result, nil
}

// Library 在 ctx 下读取 id，统一缺失错误供应用映射原 BadRequest。
func (s *MediaStore) Library(ctx context.Context, id string) (domain.Library, error) {
	row, e := s.q.LibraryByID(ctx, id)
	return libraryModel(row), databaseError(e)
}

// CreateLibrary 在 ctx 下保存 owner/name/paths/patterns；外键失败保持原内部错误。
func (s *MediaStore) CreateLibrary(ctx context.Context, owner, name string, paths, patterns []string) (domain.Library, error) {
	row, e := s.q.CreateLibrary(ctx, sqlcgen.CreateLibraryParams{Name: name, OwnerId: owner, ImportPaths: paths, ExclusionPatterns: patterns})
	return libraryModel(row), e
}

// UpdateLibrary 在 ctx 下保存 id 的 patch；原 Kysely 空更新为 500，不能当成无操作成功。
func (s *MediaStore) UpdateLibrary(ctx context.Context, id string, p domain.LibraryPatch) (domain.Library, error) {
	if p.Name == nil && p.ImportPaths == nil && p.ExclusionPatterns == nil {
		return domain.Library{}, errors.New("empty library update")
	}
	paths, patterns := []string{}, []string{}
	if p.ImportPaths != nil {
		paths = *p.ImportPaths
	}
	if p.ExclusionPatterns != nil {
		patterns = *p.ExclusionPatterns
	}
	row, e := s.q.UpdateLibrary(ctx, sqlcgen.UpdateLibraryParams{ID: id, Name: p.Name, Paths: paths, Patterns: patterns, SetPaths: p.ImportPaths != nil, SetPatterns: p.ExclusionPatterns != nil})
	return libraryModel(row), e
}

// DeleteLibrary 在 ctx 下仅标记 id，不在 API 删除媒体文件或数据库引用。
func (s *MediaStore) DeleteLibrary(ctx context.Context, id string) error {
	return s.q.SoftDeleteLibrary(ctx, id)
}

// LibraryStatistics 在 ctx 下对 id 的真实统计补齐 total；缺失仍返回 ErrNotFound。
func (s *MediaStore) LibraryStatistics(ctx context.Context, id string) (domain.LibraryStatistics, error) {
	r, e := s.q.LibraryStatistics(ctx, id)
	return domain.LibraryStatistics{Photos: r.Photos, Videos: r.Videos, Total: r.Photos + r.Videos, Usage: r.Usage}, databaseError(e)
}

// RegisteredExternalMedia 在 ctx 下只确认 path 的登记，不授予任何账号资源权限。
func (s *MediaStore) RegisteredExternalMedia(ctx context.Context, path string) (bool, error) {
	return s.q.RegisteredExternalMedia(ctx, path)
}
