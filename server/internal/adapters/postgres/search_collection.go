package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
)

func collectionConditions(user string, q domain.CollectionSearch) (searchSQL, error) {
	b := searchSQL{conditions: []string{`asset."deletedAt" IS NULL`, `asset.type IN ('IMAGE','VIDEO')`}}
	viewer := b.bind(user)
	if q.AlbumIDs != nil {
		b.conditions = append(b.conditions, `asset.visibility IN ('timeline','archive')`, `EXISTS (SELECT 1 FROM album_asset aa JOIN album a ON a.id=aa."albumId" AND a."deletedAt" IS NULL JOIN album_user au ON au."albumId"=a.id WHERE aa."assetId"=asset.id AND au."userId"=`+viewer+` AND a.id=ANY(`+b.bind(q.AlbumIDs)+`::uuid[]))`)
		return b, nil
	}
	b.conditions = append(b.conditions, `asset.visibility='timeline'`, `asset."ownerId"=`+viewer, `NOT EXISTS (SELECT 1 FROM album_asset aa JOIN album a ON a.id=aa."albumId" WHERE aa."assetId"=asset.id AND a."deletedAt" IS NULL)`)
	if len(q.ExcludedIDs) > 0 {
		b.conditions = append(b.conditions, "asset.id <> ALL("+b.bind(q.ExcludedIDs)+"::uuid[])")
	}
	// 未知的 EXIF 值不表示命中。每条规则内部取交集，任意一条命中即排除。
	for _, rule := range q.Legacy {
		if rule.Visibility != "" && rule.Visibility != "timeline" {
			continue
		}
		parts := []string{"true"}
		if rule.WithEXIF {
			parts = append(parts, `asset_exif."assetId" IS NOT NULL`)
		}
		for _, term := range rule.Terms {
			part, e := b.legacyTerm(term, false)
			if e != nil {
				return b, e
			}
			if part != "" {
				parts = append(parts, "("+part+")")
			}
		}
		b.conditions = append(b.conditions, "("+strings.Join(parts, " AND ")+") IS NOT TRUE")
	}
	for _, rule := range q.Structured {
		top, e := b.structuredBranch(rule.Filter)
		if e != nil {
			return b, e
		}
		var alternatives []string
		for _, branch := range rule.Or {
			part, e := b.structuredBranch(branch)
			if e != nil {
				return b, e
			}
			alternatives = append(alternatives, part)
		}
		if len(alternatives) > 0 {
			top += " AND (" + strings.Join(alternatives, " OR ") + ")"
		}
		b.conditions = append(b.conditions, "("+top+") IS NOT TRUE")
	}
	return b, nil
}

func (s *MediaStore) SearchCollection(ctx context.Context, user string, q domain.CollectionSearch) (domain.SearchPage, int64, error) {
	const size = 100
	b, e := collectionConditions(user, q)
	if e != nil {
		return domain.SearchPage{}, 0, e
	}
	count := "0::bigint"
	if q.Page == 1 {
		count = "count(*) OVER()"
	}
	sql := `SELECT asset.id::text,` + count + ` FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE ` + strings.Join(b.conditions, " AND ") + ` ORDER BY asset."fileCreatedAt" DESC,asset.id DESC LIMIT 101 OFFSET ` + b.bind((q.Page-1)*size)
	rows, e := s.pool.Query(ctx, sql, b.args...)
	if e != nil {
		return domain.SearchPage{}, 0, e
	}
	defer rows.Close()
	var ids []string
	var total int64
	for rows.Next() {
		var id string
		if e = rows.Scan(&id, &total); e != nil {
			return domain.SearchPage{}, 0, e
		}
		ids = append(ids, id)
	}
	if e = rows.Err(); e != nil {
		return domain.SearchPage{}, 0, e
	}
	page := domain.SearchPage{HasNext: len(ids) > size}
	if page.HasNext {
		ids = ids[:size]
	}
	if len(ids) > 0 {
		page.Items, e = s.unifiedDetails(ctx, ids, ids, domain.SmartSearchRequest{Legacy: domain.MetadataSearch{WithEXIF: true}})
	}
	return page, total, e
}
