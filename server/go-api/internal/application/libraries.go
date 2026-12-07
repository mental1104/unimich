package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// Libraries 组织管理员外部库 CRUD、实际路径验证和原 worker 任务，不运行第二份扫描器。
type Libraries struct {
	store  ports.LibraryStore
	files  ports.LibraryFilesystem
	jobs   ports.LibraryJobs
	events ports.LibraryEvents
}

// NewLibraries 绑定 store/files/jobs/events；不扫描磁盘或清理既有队列。
func NewLibraries(store ports.LibraryStore, files ports.LibraryFilesystem, jobs ports.LibraryJobs, events ports.LibraryEvents) *Libraries {
	return &Libraries{store: store, files: files, jobs: jobs, events: events}
}

// List 在 ctx 下列出全部有效库；管理员与 API Key 权限由传输边界检查。
func (s *Libraries) List(ctx context.Context) ([]domain.Library, error) {
	return s.store.Libraries(ctx)
}

// Get 在 ctx 下查 id，缺失映射原 Library not found 400。
func (s *Libraries) Get(ctx context.Context, id string) (domain.Library, error) {
	row, e := s.store.Library(ctx, id)
	if errors.Is(e, ports.ErrNotFound) {
		e = fault(domain.Invalid, "Library not found")
	}
	return row, e
}

// Create 在 ctx 下创建 owner 的库，p 缺失值采用源默认值，不隐式验证 importPaths。
func (s *Libraries) Create(ctx context.Context, owner string, p domain.LibraryPatch) (domain.Library, error) {
	name := "New External Library"
	if p.Name != nil {
		name = *p.Name
	}
	paths := []string{}
	if p.ImportPaths != nil {
		paths = *p.ImportPaths
	}
	patterns := []string{"**/@eaDir/**", "**/._*", "**/#recycle/**", "**/#snapshot/**", "**/.stversions/**", "**/.stfolder/**"}
	if p.ExclusionPatterns != nil {
		patterns = *p.ExclusionPatterns
	}
	row, e := s.store.CreateLibrary(ctx, owner, name, paths, patterns)
	if e != nil {
		return row, fault(domain.Internal, "Failed to create library")
	}
	return row, s.events.LibraryChanged(ctx, "LibraryCreate")
}

// Validate 在 ctx 下校验 paths；原 validate 接口不读取库 id，空列表返回 []。
func (s *Libraries) Validate(ctx context.Context, paths []string) ([]domain.LibraryPathValidation, error) {
	result := make([]domain.LibraryPathValidation, 0, len(paths))
	for _, path := range paths {
		row, e := s.files.ValidateLibraryPath(ctx, path)
		if e != nil {
			return nil, e
		}
		result = append(result, row)
	}
	return result, nil
}

// Update 在 ctx 下先检查 id，再验证 p 的全部 importPaths，失败不部分写入。
func (s *Libraries) Update(ctx context.Context, id string, p domain.LibraryPatch) (domain.Library, error) {
	if _, e := s.Get(ctx, id); e != nil {
		return domain.Library{}, e
	}
	if p.ImportPaths != nil {
		rows, e := s.Validate(ctx, *p.ImportPaths)
		if e != nil {
			return domain.Library{}, e
		}
		for _, row := range rows {
			if !row.Valid {
				return domain.Library{}, fault(domain.Invalid, "Invalid import path: "+row.Message)
			}
		}
	}
	row, e := s.store.UpdateLibrary(ctx, id, p)
	if e != nil {
		return row, fault(domain.Internal, "Failed to update library")
	}
	return row, s.events.LibraryChanged(ctx, "LibraryUpdate")
}

// Delete 在 ctx 下先验证 id，软删除后投递原任务，再发布事件；后两步失败不回滚已保存状态。
func (s *Libraries) Delete(ctx context.Context, id string) error {
	if _, e := s.Get(ctx, id); e != nil {
		return e
	}
	if e := s.store.DeleteLibrary(ctx, id); e != nil {
		return e
	}
	if e := s.jobs.DeleteLibrary(ctx, id); e != nil {
		return e
	}
	return s.events.LibraryChanged(ctx, "LibraryDelete")
}

// Scan 在 ctx 下仅验证 id 并投递真实扫描；HTTP 204 不替代 worker 完成证据。
func (s *Libraries) Scan(ctx context.Context, id string) error {
	if _, e := s.Get(ctx, id); e != nil {
		return e
	}
	return s.jobs.ScanLibrary(ctx, id)
}

// Statistics 在 ctx 下读 id 的统计，缺失保留带 ID 的原 400 错误。
func (s *Libraries) Statistics(ctx context.Context, id string) (domain.LibraryStatistics, error) {
	row, e := s.store.LibraryStatistics(ctx, id)
	if errors.Is(e, ports.ErrNotFound) {
		e = fault(domain.Invalid, "Library "+id+" not found")
	}
	return row, e
}
