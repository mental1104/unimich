package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"path/filepath"
	"strings"
	"time"
)

// AssetRead 组合只读资产关系和文件读取，避免 HTTP 直接访问数据库或任意服务器路径。
type AssetRead struct {
	shares ports.SharedLinkStore
	store  ports.AssetReadStore
	files  ports.RecoveredMediaReader
}

// NewAssetRead 为 store/files/shares 构造查询用例；shares 只计算链接资源范围，不继承 owner 的访问权限。
func NewAssetRead(store ports.AssetReadStore, files ports.RecoveredMediaReader, shares ports.SharedLinkStore) *AssetRead {
	return &AssetRead{store: store, files: files, shares: shares}
}

// MediaDownload 是已鉴权的打开文件或重定向目标；Stream 的关闭责任属于 HTTP 层。
type MediaDownload struct {
	Stream                      io.ReadSeekCloser
	Stat                        domain.MediaFileStat
	Name, ContentType, Redirect string
}

// allowed 在 ctx 下检查 actor 对 id 的实际资源权限，PIN 解锁仅作用于本人资产。
func (s *AssetRead) allowed(ctx context.Context, actor domain.Actor, id string) (bool, error) {
	if actor.SharedLink != nil {
		ids, e := s.shares.SharedAssetAccess(ctx, actor.SharedLink.ID, []string{id})
		return stringSet(ids)[id], e
	}
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	return s.store.CanReadMedia(ctx, actor.User.ID, id, elevated)
}

// Detail 在 ctx 下返回 actor 可读取的 id；普通相册访问者不加载他人私有任务账本。
func (s *AssetRead) Detail(ctx context.Context, actor domain.Actor, id string) (domain.AssetDetail, error) {
	allowed, e := s.allowed(ctx, actor, id)
	if e != nil {
		return domain.AssetDetail{}, e
	}
	if !allowed {
		return domain.AssetDetail{}, fault(domain.Invalid, "Not found or no asset.read access")
	}
	viewerID := actor.User.ID
	if actor.SharedLink != nil {
		viewerID = "00000000-0000-0000-0000-000000000000"
	}
	result, e := s.store.AssetDetail(ctx, id, viewerID, actor.SharedLink == nil && actor.User.IsAdmin)
	if errors.Is(e, ports.ErrNotFound) {
		return result, fault(domain.Invalid, "Asset not found")
	}
	return result, e
}

// File 在 ctx 下按 actor 权限选择 id 的 kind/edited 文件，保留原 fullsize 降级与原片重定向。
func (s *AssetRead) File(ctx context.Context, actor domain.Actor, id, kind string, edited bool) (MediaDownload, error) {
	permission := "asset.view"
	if kind == "original" {
		permission = "asset.download"
	}
	allowed, e := s.allowed(ctx, actor, id)
	if e != nil {
		return MediaDownload{}, e
	}
	if actor.SharedLink != nil && kind == "original" && !actor.SharedLink.AllowDownload {
		allowed = false
	}
	if !allowed {
		failure := domain.Invalid
		if kind == "original" || kind == "video" {
			failure = domain.Missing
		}
		return MediaDownload{}, fault(failure, "Not found or no "+permission+" access")
	}
	// 原分享原片/缩略图入口强制优先编辑版；视频播放维持原专用定位规则。
	if actor.SharedLink != nil && kind != "video" {
		edited = true
	}
	selection, e := s.store.AssetFile(ctx, id, kind, edited)
	if e != nil {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	if kind == "fullsize" && domain.WebImage(selection.OriginalPath) && !edited {
		return MediaDownload{Redirect: "original"}, nil
	}
	if kind == "fullsize" && selection.Path == nil {
		return MediaDownload{Redirect: "preview"}, nil
	}
	path := selection.OriginalPath
	if selection.Path != nil {
		path = *selection.Path
	}
	if kind != "original" && kind != "video" && selection.Path == nil {
		return MediaDownload{}, fault(domain.Missing, "Asset media not found")
	}
	if kind == "original" && selection.Path == nil && selection.RestoreRequired {
		stream, stat, extension, err := s.files.OpenRecoveredMedia(ctx, path, selection.BackupMetadata)
		if err != nil {
			return MediaDownload{}, err
		}
		name := strings.TrimSuffix(filepath.Base(selection.OriginalName), filepath.Ext(selection.OriginalName)) + filepath.Ext(selection.OriginalName)
		return MediaDownload{Stream: stream, Stat: stat, Name: name, ContentType: domain.MediaMIME("original." + extension)}, nil
	}
	stream, stat, e := s.files.OpenMedia(ctx, path)
	if e != nil {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	name := ""
	if kind != "video" {
		base := filepath.Base(selection.OriginalName)
		base = strings.TrimSuffix(base, filepath.Ext(base))
		suffix := ""
		if kind != "original" {
			suffix = "_" + kind
		}
		name = base + suffix + filepath.Ext(path)
	}
	return MediaDownload{Stream: stream, Stat: stat, Name: name, ContentType: domain.MediaMIME(path)}, nil
}

// Captions 与详情共用可读范围，不向公开链接提供转写文本。
func (s *AssetRead) Captions(ctx context.Context, actor domain.Actor, id string) ([]domain.SpeechMatch, error) {
	if actor.SharedLink != nil {
		return nil, fault(domain.Invalid, "Not found or no asset.read access")
	}
	allowed, err := s.allowed(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, fault(domain.Invalid, "Not found or no asset.read access")
	}
	return s.store.AssetCaptions(ctx, id)
}
