package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"path/filepath"
	"strings"
)

// PhotoEdit 编排独立工作台版本与已存文件，所有源资产权限在读取历史前重新检查。
// 当前只读路径不启动分析；后续写入仍必须显式申请，不因GET而恢复后台任务。
type PhotoEdit struct {
	root            string
	analysisEnabled bool
	read            *AssetRead
	assets          ports.AssetReadStore
	versions        ports.PhotoEditStore
	files           ports.PhotoEditFiles
	progress        func(string) *domain.PhotoEditProgress
}

// NewPhotoEdit 借用原资源权限和工作台端口；root保留原始配置，analysisEnabled仅表示管理员分析开关。
func NewPhotoEdit(root string, analysisEnabled bool, read *AssetRead, assets ports.AssetReadStore, versions ports.PhotoEditStore, files ports.PhotoEditFiles) *PhotoEdit {
	return &PhotoEdit{root: root, analysisEnabled: analysisEnabled, read: read, assets: assets, versions: versions, files: files}
}

// Projects 在ctx下返回actor的项目；未配置根时关闭列表，原相对路径仍在状态中表示enabled。
func (s *PhotoEdit) Projects(ctx context.Context, actor domain.Actor) (bool, bool, []domain.PhotoEditProject, error) {
	if s.root == "" {
		return false, s.analysisEnabled, []domain.PhotoEditProject{}, nil
	}
	rows, e := s.versions.PhotoEditProjects(ctx, actor.User.ID)
	return true, s.analysisEnabled, rows, e
}

// source 在ctx下按原先后顺序检查绝对根、asset.read、本人IMAGE及可见/未删除状态。
// 它不要求源文件存在或工作台磁盘可写，已保存历史无需模型参与。
func (s *PhotoEdit) source(ctx context.Context, actor domain.Actor, id string) (domain.AssetDetail, error) {
	if !filepath.IsAbs(s.root) {
		return domain.AssetDetail{}, fault(domain.Unavailable, "Configure an absolute IMMICH_PHOTO_EDIT_DIR")
	}
	return s.ownedPhoto(ctx, actor, id)
}

// ownedPhoto 公用原片授权与本人图片校验，GPS 补位无需配置工作台目录。
func (s *PhotoEdit) ownedPhoto(ctx context.Context, actor domain.Actor, id string) (domain.AssetDetail, error) {
	allowed, e := s.read.allowed(ctx, actor, id)
	if e != nil {
		return domain.AssetDetail{}, e
	}
	if !allowed || strings.ToLower(id) != id {
		return domain.AssetDetail{}, fault(domain.Invalid, "Not found or no asset.read access")
	}
	source, e := s.assets.AssetDetail(ctx, id, actor.User.ID, false)
	if e != nil && !errors.Is(e, ports.ErrNotFound) {
		return source, e
	}
	if errors.Is(e, ports.ErrNotFound) || source.OwnerID != actor.User.ID || source.Type != "IMAGE" || source.DeletedAt != nil || (source.Visibility != "timeline" && source.Visibility != "archive") {
		return source, fault(domain.Missing, "Photo edit workbench requires an owned, visible photo")
	}
	return source, nil
}

// List 在ctx下为actor/id返回原片现名与按原时间排序的历史，不读取报告或派生文件。
func (s *PhotoEdit) List(ctx context.Context, actor domain.Actor, id string) (string, []domain.PhotoEditVersion, error) {
	source, e := s.source(ctx, actor, id)
	if e != nil {
		return "", nil, e
	}
	rows, e := s.versions.PhotoEditVersions(ctx, actor.User.ID, id)
	for i := range rows {
		rows[i] = s.withProgress(rows[i])
	}
	return source.OriginalName, rows, e
}

// version 在ctx下限定actor/assetID/id；原片授权由调用者先完成，无行返回原404。
func (s *PhotoEdit) version(ctx context.Context, actor domain.Actor, assetID, id string) (domain.PhotoEditVersion, error) {
	row, e := s.versions.PhotoEditVersion(ctx, actor.User.ID, assetID, id)
	if errors.Is(e, ports.ErrNotFound) {
		return row, fault(domain.Missing, "Photo edit version not found")
	}
	return s.withProgress(row), e
}

// withProgress 给已授权row附加独立进度副本；读取不会创建任务或触发模型调用。
func (s *PhotoEdit) withProgress(row domain.PhotoEditVersion) domain.PhotoEditVersion {
	if s.progress != nil {
		row.Progress = s.progress(row.ID)
	}
	return row
}

// Get 在ctx下返回actor的assetID/id及已完成报告；pending/failed的report显式为null，读取不会重试。
func (s *PhotoEdit) Get(ctx context.Context, actor domain.Actor, assetID, id string) (domain.PhotoEditVersion, json.RawMessage, error) {
	if _, e := s.source(ctx, actor, assetID); e != nil {
		return domain.PhotoEditVersion{}, nil, e
	}
	row, e := s.version(ctx, actor, assetID, id)
	if e != nil {
		return row, nil, e
	}
	if row.State != "ready" {
		return row, nil, nil
	}
	report, e := s.files.Report(ctx, row.OwnerID, row.ID)
	return row, report, e
}

// File 在ctx下重新授权actor/assetID/id后选择固定kind；StreamableFile行为由HTTP层实现。
// 返回的流归调用者关闭，image/report为附件，其余为inline；上传预览在分析未完成时仍可浏览。
func (s *PhotoEdit) File(ctx context.Context, actor domain.Actor, assetID, id, kind string) (MediaDownload, string, error) {
	if _, e := s.source(ctx, actor, assetID); e != nil {
		return MediaDownload{}, "", e
	}
	row, e := s.version(ctx, actor, assetID, id)
	if e != nil {
		return MediaDownload{}, "", e
	}
	if row.State != "ready" && (row.Kind == "codex" || kind == "report" || kind == "original") {
		return MediaDownload{}, "", fault(domain.Missing, "Photo edit result is not ready")
	}
	if kind == "annotation" && row.Kind != "codex" {
		return MediaDownload{}, "", fault(domain.Missing, "Photo edit file is unavailable")
	}
	name, content, disposition := "", "", "inline"
	switch kind {
	case "original":
		name, content = "original-input.jpg", "image/jpeg"
	case "preview":
		name, content = "preview.jpg", "image/jpeg"
	case "annotation":
		name, content = "annotation.png", "image/png"
	case "image":
		name = "image." + row.Extension
		content = map[string]string{"jpg": "image/jpeg", "png": "image/png", "webp": "image/webp", "tiff": "image/tiff", "heic": "image/heic"}[row.Extension]
		if content == "" {
			content = "application/octet-stream"
		}
		disposition = `attachment; filename="` + name + `"`
	case "report":
		name, content, disposition = "report.md", "text/markdown; charset=utf-8", `attachment; filename="report.md"`
	default:
		return MediaDownload{}, "", fault(domain.Missing, "Photo edit file is unavailable")
	}
	stream, info, e := s.files.File(ctx, row.OwnerID, row.ID, name)
	if e != nil {
		return MediaDownload{}, "", fault(domain.Missing, "Photo edit file is unavailable")
	}
	return MediaDownload{Stream: stream, Stat: info, Name: name, ContentType: content}, disposition, nil
}
