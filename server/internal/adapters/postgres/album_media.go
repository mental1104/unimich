package postgres

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/mental1104/immich/server/internal/domain"
)

// 两个子查询共用条件和快照，均在首个匹配项停止。不要截断原规则中的媒体类型。
func (s *MediaStore) probeAlbumMedia(ctx context.Context, b searchSQL) (*domain.AlbumMedia, error) {
	from := ` FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE (` + strings.Join(b.conditions, " AND ") + `)`
	var m domain.AlbumMedia
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1`+from+` AND asset.type='IMAGE'), EXISTS(SELECT 1`+from+` AND asset.type='VIDEO')`, b.args...).Scan(&m.Image, &m.Video)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *MediaStore) albumMediaConditions(ctx context.Context, user string, elevated bool, f domain.AlbumMediaFilter) (searchSQL, error) {
	// 解析 JSON 对象的遍历顺序不固定，统一同一层 AND 条件顺序以便复用缓存。
	if f.Structured != nil {
		order := func(a, b domain.SearchCondition) int { return strings.Compare(string(a.Field), string(b.Field)) }
		slices.SortStableFunc(f.Structured.Filter.Conditions, order)
		for _, branch := range f.Structured.Or {
			slices.SortStableFunc(branch.Conditions, order)
		}
		return s.portraitConditions(ctx, user, *f.Structured)
	}
	slices.SortStableFunc(f.Legacy.Terms, func(a, b domain.SearchTerm) int { return strings.Compare(string(a.Field), string(b.Field)) })
	return legacySearchConditions(user, elevated, *f.Legacy, true)
}

// 每个分区最多四路查询。按账号、授权后的谓词和图库版本缓存两位标记，
// 复用总数缓存的失效规则，使用独立键空间；批次内只读取两次版本。
func (s *MediaStore) SearchAlbumMedia(ctx context.Context, user string, elevated bool, filters []domain.AlbumMediaFilter) ([]*domain.AlbumMedia, error) {
	version := ""
	if s.AlbumCounts != nil {
		version = s.albumCountRevision(ctx, user)
	}
	out := make([]*domain.AlbumMedia, len(filters))
	keys := make([]string, len(filters))
	jobs := make(chan int, len(filters))
	for i, f := range filters {
		if f.Legacy != nil || f.Structured != nil {
			jobs <- i
		}
	}
	close(jobs)
	var wg sync.WaitGroup
	for range min(4, len(filters)) {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				b, err := s.albumMediaConditions(ctx, user, elevated, filters[i])
				if err != nil {
					continue
				}
				if version != "" {
					if key := albumCountKey(user, version, b); key != "" {
						keys[i] = "media:v1:" + key
						if n, ok := s.AlbumCounts.ReadAlbumCount(ctx, keys[i]); ok && n >= 0 && n <= 3 {
							out[i] = &domain.AlbumMedia{Image: n&1 != 0, Video: n&2 != 0}
							keys[i] = ""
							continue
						}
					}
				}
				out[i], _ = s.probeAlbumMedia(ctx, b)
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if version != "" && slices.ContainsFunc(keys, func(k string) bool { return k != "" }) && version == s.albumCountRevision(ctx, user) {
		for i, key := range keys {
			if key == "" || out[i] == nil {
				continue
			}
			var bits int64
			if out[i].Image {
				bits |= 1
			}
			if out[i].Video {
				bits |= 2
			}
			s.AlbumCounts.WriteAlbumCount(ctx, key, bits)
		}
	}
	return out, ctx.Err()
}
