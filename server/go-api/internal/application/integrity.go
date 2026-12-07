package application

import (
	"context"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"path/filepath"
	"strings"
)

// Integrity 保留管理员报告查询、下载及三种删除分支，任何路径删除前重查真实引用。
type Integrity struct {
	store  ports.IntegrityStore
	files  ports.IntegrityFiles
	events ports.DuplicateEvents
}

// NewIntegrity 注入 store/files/events，连接生命周期归装配层，不自动扫描或清理任何报告。
func NewIntegrity(store ports.IntegrityStore, files ports.IntegrityFiles, events ports.DuplicateEvents) *Integrity {
	return &Integrity{store: store, files: files, events: events}
}

// Summary 在 ctx 下返回全实例报告计数，由传输层先检查管理员与 maintenance scope。
func (s *Integrity) Summary(ctx context.Context) (map[string]int64, error) {
	return s.store.IntegritySummary(ctx)
}

// Page 在 ctx 下按 query 读取原分页，不将格式错误的 cursor 静默视为首页。
func (s *Integrity) Page(ctx context.Context, query domain.IntegrityQuery) (domain.IntegrityPage, error) {
	return s.store.IntegrityPage(ctx, query)
}

// CSV 在 ctx 下按 reportType 流式写入 writer，保留 null 字面量和仅 path 双引号转义的原格式。
func (s *Integrity) CSV(ctx context.Context, reportType string, writer io.Writer) error {
	if _, e := io.WriteString(writer, "id,type,assetId,fileAssetId,path\n"); e != nil {
		return e
	}
	return s.store.IntegrityCSV(ctx, reportType, func(item domain.IntegrityItem) error {
		asset, file := "null", "null"
		if item.AssetID != nil {
			asset = *item.AssetID
		}
		if item.FileAssetID != nil {
			file = *item.FileAssetID
		}
		_, e := fmt.Fprintf(writer, "%s,%s,%s,%s,\"%s\"\n", item.ID, item.Type, asset, file, strings.ReplaceAll(item.Path, "\"", "\"\""))
		return e
	})
}

// File 在 ctx 下只打开 id 报告登记的文件；与原 sendFile 一致，把查询及打开错误映射为 404。
func (s *Integrity) File(ctx context.Context, id string) (MediaDownload, error) {
	item, e := s.store.IntegrityByID(ctx, id)
	if e != nil {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	stream, stat, e := s.files.OpenIntegrityFile(ctx, item.Path)
	if e != nil {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	return MediaDownload{Stream: stream, Stat: stat, Name: filepath.Base(item.Path), ContentType: "application/octet-stream"}, nil
}

// Delete 在 ctx 下处理 id；资产分支先标记再向 actor 房间发事件，文件引用分支仅删 DB，孤立文件分支重查引用后 unlink。
func (s *Integrity) Delete(ctx context.Context, actor domain.Actor, id string) error {
	item, e := s.store.IntegrityByID(ctx, id)
	if e != nil {
		return e
	}
	if item.AssetID != nil {
		if e = s.store.TrashIntegrityAsset(ctx, *item.AssetID); e != nil {
			return e
		}
		if e = s.events.AssetsTrashed(ctx, actor.User.ID, []string{*item.AssetID}); e != nil {
			return e
		}
		return s.store.DeleteIntegrityReport(ctx, id)
	}
	if item.FileAssetID != nil {
		return s.store.DeleteAssetFile(ctx, *item.FileAssetID)
	}
	tracked, e := s.store.IntegrityPathTracked(ctx, item.Path)
	if e != nil {
		return e
	}
	if !tracked {
		if e = s.files.UnlinkIntegrityFile(ctx, item.Path); e != nil {
			return e
		}
	}
	return s.store.DeleteIntegrityReport(ctx, id)
}
