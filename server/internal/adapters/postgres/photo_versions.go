package postgres

import (
	"bytes"
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
)

// 旧堆叠没有创建来源。只描述当前文件关系，不断言创建者或重新触发预览分析。
func versionSet(members []photo) bool {
	if len(members) < 2 {
		return false
	}
	for _, a := range members {
		a.StackId = nil
		match := true
		for _, b := range members {
			if a.ID == b.ID {
				continue
			}
			b.StackId = nil
			kind := comparePair(a, b)
			if kind != "raw" && !(kind == "visual" && len(a.Thumbhash) > 0 && bytes.Equal(a.Thumbhash, b.Thumbhash)) {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// 只读取本人完整且可见的小组。先限制组大小，再批量复用配对查询，避免逐张读取。
func (s *MediaStore) PhotoVersionStacks(ctx context.Context, owner string, ids []string) ([]string, error) {
	result := []string{}
	rows, err := s.pool.Query(ctx, `SELECT s.id, array_agg(a.id::text),bool_or(v.id IS NOT NULL AND source."stackId"=s.id) IS TRUE
 FROM stack s JOIN asset a ON a."stackId"=s.id
 LEFT JOIN fork_photo_edit_version v ON v.id=a.id AND v."ownerId"=$1 AND v."committedAt" IS NOT NULL
 LEFT JOIN asset source ON source.id=v."assetId" AND source."ownerId"=$1 AND source."deletedAt" IS NULL
 WHERE s."ownerId"=$1 AND s.id=ANY($2::uuid[]) AND a."deletedAt" IS NULL
 GROUP BY s.id HAVING count(*) BETWEEN 2 AND 16 AND bool_and(a."ownerId"=$1 AND a.visibility IN ('timeline','archive') AND a.type='IMAGE' AND NOT a."isOffline")`, owner, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var assets []string
	sizes := map[string]int{}
	for rows.Next() {
		var id string
		var members []string
		var explicit bool
		if err := rows.Scan(&id, &members, &explicit); err != nil {
			return nil, err
		}
		if explicit {
			result = append(result, id)
			continue
		}
		assets = append(assets, members...)
		sizes[id] = len(members)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(assets) == 0 {
		return result, nil
	}
	data, err := s.q.PhotoPairRows(ctx, sqlcgen.PhotoPairRowsParams{OwnerID: owner, Ids: assets})
	if err != nil {
		return nil, err
	}
	groups := map[string][]photo{}
	for _, item := range data {
		if item.StackId != nil {
			groups[*item.StackId] = append(groups[*item.StackId], item)
		}
	}
	for id, group := range groups {
		if len(group) == sizes[id] && versionSet(group) {
			result = append(result, id)
		}
	}
	return result, nil
}
