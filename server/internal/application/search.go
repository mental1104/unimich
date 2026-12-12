package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

// Search 组织只读搜索及目录分流，资源权限先于实际查询。
type Search struct {
	store  ports.SearchStore
	shares ports.SharedLinkStore
}

// NewSearch 为 store/shares 创建搜索用例，不缓存媒体；shares 用于独立分享范围而非 owner 全库权限。
func NewSearch(store ports.SearchStore, shares ports.SharedLinkStore) *Search {
	return &Search{store: store, shares: shares}
}

// Metadata 在 ctx 下为 actor 搜索 query；目录文字优先规则沿用 Fork，输入切片复制后才移除已消费条件。
func (s *Search) Metadata(ctx context.Context, actor domain.Actor, query domain.MetadataSearch) (domain.SearchPage, error) {
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	if actor.SharedLink == nil && len(query.AlbumIDs) == 0 {
		for _, field := range []domain.SearchField{"description", "originalFileName", "originalPath", "ocr"} {
			found := -1
			for i, term := range query.Terms {
				if term.Field == field && term.Text != "" {
					found = i
					break
				}
			}
			if found < 0 {
				continue
			}
			text := query.Terms[found].Text
			ids, e := s.store.SearchAlbumText(ctx, actor.User.ID, text)
			if e != nil {
				return domain.SearchPage{}, e
			}
			if len(ids) > 0 {
				query.AlbumIDsAny = ids
				query.Seed = actor.User.ID + ":" + text
				terms := append([]domain.SearchTerm{}, query.Terms[:found]...)
				query.Terms = append(terms, query.Terms[found+1:]...)
			}
			break
		}
	}
	if query.Visibility == "locked" && !elevated {
		return domain.SearchPage{}, fault(domain.Unauthenticated, "Elevated permission is required")
	}
	if actor.SharedLink != nil && len(query.AlbumIDs) == 0 {
		return domain.SearchPage{}, fault(domain.Invalid, "Shared link access is only allowed in combination with an albumIds filter")
	}
	for _, id := range append(append([]string{}, query.AlbumIDs...), query.AlbumIDsAny...) {
		ok, e := s.canReadSearchAlbum(ctx, actor, id)
		if e != nil {
			return domain.SearchPage{}, e
		}
		if !ok {
			return domain.SearchPage{}, fault(domain.Invalid, "Not found or no album.read access")
		}
	}
	// 分享映射永远隐藏人物；不额外加载 owner 的人物关系，但保留所有筛选谓词。
	if actor.SharedLink != nil {
		query.WithPeople = false
	}
	return s.store.SearchMetadata(ctx, actor.User.ID, elevated, query)
}

// canReadSearchAlbum 在 ctx 下为 actor 检查 id，分享每次查当前链接，不借用普通成员身份。
func (s *Search) canReadSearchAlbum(ctx context.Context, actor domain.Actor, id string) (bool, error) {
	if actor.SharedLink != nil {
		return s.shares.SharedAlbumAccess(ctx, actor.SharedLink.ID, id)
	}
	return s.store.CanDownloadAlbum(ctx, actor.User.ID, id)
}

func (s *Search) Collection(ctx context.Context, actor domain.Actor, q domain.CollectionSearch) (domain.SearchPage, int64, error) {
	if actor.SharedLink != nil {
		return domain.SearchPage{}, 0, fault(domain.Invalid, "Shared links cannot access collections")
	}
	return s.store.SearchCollection(ctx, actor.User.ID, q)
}
