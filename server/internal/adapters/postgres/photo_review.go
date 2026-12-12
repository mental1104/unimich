package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"path"
	"strings"
	"time"
)

// 按需只读预览。按所有者、图库和可见范围分桶，不在队列轮询里扫描图片。
// 密集时间段限制每张图比较数量，避免成千上万张相同默认日期的图片两两展开。
func previewPairs(ctx context.Context, rows []photo, offset int) (domain.PhotoPairPreview, error) {
	p := domain.PhotoPairPreview{Checked: len(rows), Items: []domain.PhotoPair{}}
	type key struct {
		library, visibility, name string
		external                  bool
		second                    int64
	}
	groups := map[key][]int{}
	for i, a := range rows {
		if e := ctx.Err(); e != nil {
			return p, e
		}
		if a.StackId != nil {
			p.Paired++
		}
		k := key{library: textValue(a.LibraryId), visibility: string(a.Visibility), external: a.IsExternal}
		seen := map[int]bool{}
		visit := func(k key) {
			for _, j := range groups[k] {
				if seen[j] {
					continue
				}
				seen[j] = true
				b := rows[j]
				reason := comparePair(a, b)
				if reason == "" {
					continue
				}
				if p.Candidates >= offset && len(p.Items) < 40 {
					x, y := a, b
					if rawExt.MatchString(x.OriginalFileName) || y.StackId != nil {
						x, y = y, x
					}
					p.Items = append(p.Items, domain.PhotoPair{First: x.ID, Second: y.ID, FirstName: x.OriginalFileName, SecondName: y.OriginalFileName, Reason: reason})
				}
				p.Candidates++
			}
		}
		add := func(k key) {
			if len(groups[k]) < 128 {
				groups[k] = append(groups[k], i)
			}
		}
		if n := rootName(a); n != "" {
			k.name = strings.ToLower(path.Dir(a.OriginalPath)) + "/" + n
			visit(k)
			add(k)
		}
		if a.DateTimeOriginal != nil {
			k.name = ""
			// 跨目录按真实拍摄时间取候选，兼容 RAW 和成片的有限时差。
			for delta := -2; delta <= 2; delta++ {
				k.second = a.DateTimeOriginal.Add(time.Duration(delta) * time.Second).Unix()
				visit(k)
			}
			k.second = a.DateTimeOriginal.Unix()
			add(k)
		}
	}
	return p, nil
}

func (s *MediaStore) PreviewPhotoPairs(ctx context.Context, owner string, offset int) (domain.PhotoPairPreview, error) {
	rows, e := s.q.PhotoPairRows(ctx, sqlcgen.PhotoPairRowsParams{OwnerID: owner, History: true})
	if e != nil {
		return domain.PhotoPairPreview{}, e
	}
	return previewPairs(ctx, rows, offset)
}
func (s *MediaStore) ConfirmPhotoPair(ctx context.Context, owner, first, second string) (string, error) {
	rows, e := s.q.PhotoPairRows(ctx, sqlcgen.PhotoPairRowsParams{OwnerID: owner, Ids: []string{first, second}})
	if e != nil || len(rows) != 2 {
		return "", e
	}
	if rows[0].ID != first {
		rows[0], rows[1] = rows[1], rows[0]
	}
	if comparePair(rows[0], rows[1]) == "" {
		return "", nil
	}
	return commitPhotoPair(ctx, s.pool, owner, rows[0], rows[1])
}
