package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Download 组合下载规划、资源权限和 ZIP 流，保留 API Key scope 与内部资源检查的区别。
type Download struct {
	shares       ports.SharedLinkStore
	store        ports.DownloadStore
	read         ports.AssetReadStore
	files        ports.ArchiveFiles
	embeddedRoot string
}

// NewDownload 为 store/read/files/shares 装配下载；mediaRoot 只分类原 Android 运动文件，分享另查真实范围。
func NewDownload(store ports.DownloadStore, read ports.AssetReadStore, files ports.ArchiveFiles, mediaRoot string, shares ports.SharedLinkStore) *Download {
	return &Download{shares: shares, store: store, read: read, files: files, embeddedRoot: filepath.Join(mediaRoot, "encoded-video")}
}

// requireAssets 在 ctx 下检查 actor 对 ids 每项的 asset.download 权限，不把普通相册成员或管理员扩展为全局访问。
func (s *Download) requireAssets(ctx context.Context, actor domain.Actor, ids []string) error {
	if actor.SharedLink != nil {
		allowed := map[string]bool{}
		if actor.SharedLink.AllowDownload {
			rows, e := s.shares.SharedAssetAccess(ctx, actor.SharedLink.ID, ids)
			if e != nil {
				return e
			}
			allowed = stringSet(rows)
		}
		for _, id := range ids {
			if !allowed[id] {
				return fault(domain.Invalid, "Not found or no asset.download access")
			}
		}
		return nil
	}
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	for _, id := range ids {
		allowed, e := s.read.CanReadMedia(ctx, actor.User.ID, id, elevated)
		if e != nil {
			return e
		}
		if !allowed {
			return fault(domain.Invalid, "Not found or no asset.download access")
		}
	}
	return nil
}

// Plan 在 ctx 下为 actor 的 selection 计算分组；加入超目标文件后才切换分组，沿用原算法。
func (s *Download) Plan(ctx context.Context, actor domain.Actor, selection domain.DownloadSelection) (domain.DownloadPlan, error) {
	switch {
	case selection.AssetIDs != nil:
		if e := s.requireAssets(ctx, actor, selection.AssetIDs); e != nil {
			return domain.DownloadPlan{}, e
		}
	case selection.AlbumID != nil:
		var allowed bool
		var e error
		if actor.SharedLink != nil {
			if actor.SharedLink.AllowDownload {
				allowed, e = s.shares.SharedAlbumAccess(ctx, actor.SharedLink.ID, *selection.AlbumID)
			}
		} else {
			allowed, e = s.store.CanDownloadAlbum(ctx, actor.User.ID, *selection.AlbumID)
		}
		if e != nil {
			return domain.DownloadPlan{}, e
		}
		if !allowed {
			return domain.DownloadPlan{}, fault(domain.Invalid, "Not found or no album.download access")
		}
	case selection.UserID != nil:
		if actor.SharedLink != nil || *selection.UserID != actor.User.ID {
			return domain.DownloadPlan{}, fault(domain.Invalid, "Not found or no timeline.download access")
		}
	default:
		return domain.DownloadPlan{}, fault(domain.Invalid, "assetIds, albumId, or userId is required")
	}
	rows, e := s.store.DownloadAssets(ctx, selection)
	if e != nil {
		return domain.DownloadPlan{}, e
	}
	include, e := s.store.IncludeEmbeddedVideos(ctx, actor.User.ID)
	if e != nil {
		return domain.DownloadPlan{}, e
	}
	target := selection.ArchiveSize
	if target == 0 {
		target = 4 * 1024 * 1024 * 1024
	}
	result := domain.DownloadPlan{Archives: []domain.DownloadArchive{}}
	current := domain.DownloadArchive{AssetIDs: []string{}}
	appendAsset := func(asset domain.DownloadAsset) {
		current.AssetIDs = append(current.AssetIDs, asset.ID)
		current.Size += asset.Size
		if current.Size > target {
			result.Archives = append(result.Archives, current)
			current = domain.DownloadArchive{AssetIDs: []string{}}
		}
	}
	motions := []string{}
	seen := map[string]bool{}
	for _, row := range rows {
		if row.MotionID != nil && !seen[*row.MotionID] {
			seen[*row.MotionID] = true
			motions = append(motions, *row.MotionID)
		}
		appendAsset(row)
	}
	motionRows, e := s.store.DownloadMotion(ctx, motions)
	if e != nil {
		return domain.DownloadPlan{}, e
	}
	for _, row := range motionRows {
		if !include && strings.HasPrefix(row.OriginalPath, s.embeddedRoot) {
			continue
		}
		appendAsset(row)
	}
	if len(current.AssetIDs) > 0 {
		result.Archives = append(result.Archives, current)
	}
	for _, a := range result.Archives {
		result.TotalSize += a.Size
	}
	return result, nil
}

// archiveDisplayName 清理 name 的 ZIP 路径字符、控制字符、设备名和末尾点空格，空结果沿用 unnamed。
func archiveDisplayName(name string) string {
	var result strings.Builder
	for _, r := range name {
		if r < 32 || (r >= 128 && r <= 159) || strings.ContainsRune("/\\?<>:*|\"", r) {
			continue
		}
		result.WriteRune(r)
	}
	value := result.String()
	value = strings.TrimRight(value, ". ")
	if regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(?:\..*)?$`).MatchString(value) {
		value = ""
	}
	if len(value) > 255 {
		value = value[:255]
		for !utf8.ValidString(value) {
			value = value[:len(value)-1]
		}
	}
	if value == "" {
		return "unnamed"
	}
	return value
}

// Archive 在 ctx 下核对 actor 对 ids 的权限，按 edited 选择文件并保留输入顺序及原同名 +N 规则。
// 已引用备份原貌由文件端口先重建并核验，不能把共用的NAS版本作为手机原片输出。
func (s *Download) Archive(ctx context.Context, actor domain.Actor, ids []string, edited bool) (io.ReadCloser, error) {
	// 原 getForOriginals 的空 IN 查询返回 500；兼容阶段保留可观察结果，不故意向数据库发送非法 SQL。
	if len(ids) == 0 {
		return nil, errors.New("empty archive selection is unsupported by the existing contract")
	}
	if e := s.requireAssets(ctx, actor, ids); e != nil {
		return nil, e
	}
	// 原 isEditedOnly 对所有分享强制优先编辑版本，客户端 edited=false 不能取回已有编辑前原片。
	if actor.SharedLink != nil {
		edited = true
	}
	entries := make([]domain.ArchiveEntry, 0, len(ids))
	counts := map[string]int{}
	for _, id := range ids {
		selection, e := s.read.AssetFile(ctx, id, "original", edited)
		if errors.Is(e, ports.ErrNotFound) {
			continue
		}
		if e != nil {
			return nil, e
		}
		path := selection.OriginalPath
		if selection.Path != nil {
			path = *selection.Path
		}
		name := archiveDisplayName(selection.OriginalName)
		base := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
		extension := filepath.Ext(path)
		var recovery []byte
		if selection.Path == nil && selection.RestoreRequired {
			extension = filepath.Ext(selection.OriginalName)
			recovery = append([]byte{}, selection.BackupMetadata...)
		}
		filename := base + extension
		count := counts[filename]
		counts[filename] = count + 1
		if count > 0 {
			filename = base + "+" + strconv.Itoa(count) + extension
		}
		entries = append(entries, domain.ArchiveEntry{Path: path, Name: filename, BackupMetadata: recovery})
	}
	return s.files.Archive(ctx, entries)
}
