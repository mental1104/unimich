package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"strings"
)

// Folders 保留原 owner-only timeline 目录浏览规则；PIN 解锁也不改变可见性过滤。
type Folders struct{ store ports.FolderStore }

// NewFolders 绑定 store，不读磁盘、不创建目录或重建资产路径。
func NewFolders(store ports.FolderStore) *Folders { return &Folders{store: store} }

// Paths 在 ctx 下读取 actor 的目录；权限 scope 在 HTTP 边界检查。
func (s *Folders) Paths(ctx context.Context, actor domain.Actor) ([]string, error) {
	return s.store.OriginalFolderPaths(ctx, actor.User.ID)
}

// Assets 在 ctx 下读取 actor 的 path 直接子资产；只去首尾斜杠，不折叠重复分隔符或 .、..。
func (s *Folders) Assets(ctx context.Context, actor domain.Actor, path string) ([]domain.AssetDetail, error) {
	directory := strings.Trim(path, "/")
	prefix := "/"
	if directory != "" {
		prefix = "/" + directory + "/"
	}
	prefix = strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(prefix)
	return s.store.OriginalFolderAssets(ctx, actor.User.ID, prefix)
}
