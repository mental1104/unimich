package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"path/filepath"
	"time"
)

// AssetFiles 编排文件资源权限、元数据、下载及原 worker 删除，不把相册共享权限提升为文件所有权。
type AssetFiles struct {
	store ports.AssetFileStore
	read  *AssetRead
	files ports.MediaReader
	jobs  ports.AssetFileJobs
}

// NewAssetFiles 绑定 store/read/files/jobs；只借用依赖，不创建或关闭数据库和队列连接。
func NewAssetFiles(store ports.AssetFileStore, read *AssetRead, files ports.MediaReader, jobs ports.AssetFileJobs) *AssetFiles {
	return &AssetFiles{store: store, read: read, files: files, jobs: jobs}
}

// Search 在 ctx 下校验 actor 对 query.AssetID 的 asset.read 资源范围，返回原文件列表。
func (s *AssetFiles) Search(ctx context.Context, actor domain.Actor, query domain.AssetFileQuery) ([]domain.AssetFileRecord, error) {
	allowed, e := s.read.allowed(ctx, actor, query.AssetID)
	if e != nil {
		return nil, e
	}
	if !allowed {
		return nil, fault(domain.Invalid, "Not found or no asset.read access")
	}
	return s.store.SearchAssetFiles(ctx, query)
}

// owned 在 ctx 下检查 actor 对 id 的精确文件所有权；permission 决定原稳定拒绝消息，非管理员越权开关。
func (s *AssetFiles) owned(ctx context.Context, actor domain.Actor, id, permission string) (domain.AssetFileRecord, error) {
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	allowed, e := s.store.OwnsAssetFile(ctx, actor.User.ID, id, elevated)
	if e != nil {
		return domain.AssetFileRecord{}, e
	}
	if !allowed {
		return domain.AssetFileRecord{}, fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	file, e := s.store.AssetFileByID(ctx, id)
	if errors.Is(e, ports.ErrNotFound) {
		e = fault(domain.Invalid, "Asset file not found")
	}
	return file, e
}

// Get 在 ctx 下返回 actor 本人的 id 元数据；具体 API Key scope 在传输层认证门禁检查。
func (s *AssetFiles) Get(ctx context.Context, actor domain.Actor, id string) (domain.AssetFileRecord, error) {
	return s.owned(ctx, actor, id, "assetFile.read")
}

// Download 在 ctx 下打开 actor 本人 id 的实际文件；原 sendFile 将资源/文件异常统一为 404，流归调用方关闭。
func (s *AssetFiles) Download(ctx context.Context, actor domain.Actor, id string) (MediaDownload, error) {
	file, e := s.owned(ctx, actor, id, "assetFile.download")
	if e != nil {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	stream, stat, e := s.files.OpenMedia(ctx, file.Path)
	if e != nil {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	return MediaDownload{Stream: stream, Stat: stat, Name: filepath.Base(file.Path), ContentType: domain.MediaMIME(file.Path)}, nil
}

// Delete 在 ctx 下删除 actor 本人的 id 元数据并投递原 FileDelete；sidecar 明确拒绝，队列失败保留原非事务行为。
func (s *AssetFiles) Delete(ctx context.Context, actor domain.Actor, id string) error {
	file, e := s.owned(ctx, actor, id, "assetFile.delete")
	if e != nil {
		return e
	}
	if file.Type == "sidecar" {
		return fault(domain.Invalid, "Sidecar files cannot be deleted")
	}
	if e = s.store.DeleteAssetFile(ctx, id); e != nil {
		return e
	}
	return s.jobs.DeleteAssetFiles(ctx, []string{file.Path})
}
