package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

// 每个账号、类型、对象对应一行，不改写官方 preferences。
func (s *IdentityStore) BrowseSnapshot(ctx context.Context, user, scope string) (map[string]string, error) {
	value := map[string]string{}
	err := s.pool.QueryRow(ctx, `SELECT value FROM public.user_metadata WHERE "userId"=$1 AND key=$2`, user, "fork-browse:"+scope).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return value, nil
	}
	return value, err
}

// 旧浏览器只可初始化缺失快照。不同设备并发修改排序和筛选时由 PostgreSQL 逐字段合并。
func (s *IdentityStore) MergeBrowseSnapshot(ctx context.Context, user, scope string, patch map[string]string, initial bool) error {
	data, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO public.user_metadata AS m ("userId",key,value) VALUES ($1,$2,$3::jsonb)
 ON CONFLICT ("userId",key) DO UPDATE SET value=m.value || EXCLUDED.value
 WHERE NOT $4::boolean AND NOT (m.value @> EXCLUDED.value)`, user, "fork-browse:"+scope, data, initial)
	return err
}
