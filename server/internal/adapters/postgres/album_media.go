package postgres

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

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
		for i, c := range f.Structured.Filter.Conditions {
			if c.Field == "personIds" && c.Operator == "none" {
				ids := slices.Clone(c.Value.Texts)
				slices.Sort(ids)
				f.Structured.Filter.Conditions[i].Value.Texts = ids
			}
		}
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
	return s.albumMediaBatch(ctx, user, elevated, filters, false)
}

func (s *MediaStore) albumMediaBatch(ctx context.Context, user string, elevated bool, filters []domain.AlbumMediaFilter, background bool) ([]*domain.AlbumMedia, error) {
	version := ""
	var revisionErr error
	if s.AlbumCounts != nil {
		version, revisionErr = s.albumCountRevision(ctx, user)
	}
	if background && version == "" {
		return make([]*domain.AlbumMedia, len(filters)), nil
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
	workers := min(4, len(filters))
	if background {
		workers = 1
	}
	for range workers {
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
						keys[i] = "media:v2:" + key
						if n, ok := s.AlbumCounts.ReadAlbumCount(ctx, keys[i]); ok && n >= 0 && n <= 3 {
							out[i] = &domain.AlbumMedia{Image: n&1 != 0, Video: n&2 != 0}
							keys[i] = ""
							continue
						}
					}
				}
				// 版本读取异常时仍可由增量快照事务独立核验权限和依赖，禁止写入无版本键。
				if keys[i] != "" || revisionErr != nil {
					itemCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
					out[i], _ = s.albumWitnesses(itemCtx, user, b)
					cancel()
				}
				if !background && out[i] == nil && ctx.Err() == nil {
					out[i], _ = s.probeAlbumMedia(ctx, b)
				}
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if version != "" && slices.ContainsFunc(keys, func(k string) bool { return k != "" }) {
		current, err := s.albumCountRevision(ctx, user)
		if err != nil || version != current {
			return out, ctx.Err()
		}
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
