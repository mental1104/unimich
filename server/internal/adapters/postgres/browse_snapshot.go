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
	// 旧版关闭标记在设置面板中也显示为单簿例外，显式继承可覆盖旧标记。
	if scope == "album-organization" {
		err := s.pool.QueryRow(ctx, `SELECT coalesce(jsonb_object_agg('smart:'||substr(key,length('fork-keep-pending:')+1),'false'::text),'{}'::jsonb)
 || coalesce((SELECT value FROM public.user_metadata WHERE "userId"=$1 AND key='fork-browse:album-organization'),'{}'::jsonb)
 FROM public.user_metadata WHERE "userId"=$1 AND key LIKE 'fork-keep-pending:%'`, user).Scan(&value)
		return value, err
	}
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
	// 忽略与恢复保留按批次记录的操作时间，重复提交相同状态不追加历史。
	if scope == "people-ignored" {
		_, err = s.pool.Exec(ctx, `WITH changed AS (
 INSERT INTO public.user_metadata AS m ("userId",key,value) VALUES ($1,'fork-browse:people-ignored',$2::jsonb)
 ON CONFLICT ("userId",key) DO UPDATE SET value=m.value || EXCLUDED.value
 WHERE NOT $3::boolean AND NOT (m.value @> EXCLUDED.value)
 RETURNING "userId")
 INSERT INTO public.user_metadata AS log ("userId",key,value)
 SELECT "userId",'fork-browse:people-ignore-history',jsonb_build_object('events',jsonb_build_array(jsonb_build_object('at',clock_timestamp(),'changes',$2::jsonb))) FROM changed
 ON CONFLICT ("userId",key) DO UPDATE SET value=jsonb_build_object('events',(log.value->'events') || (EXCLUDED.value->'events'))`, user, data, initial)
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO public.user_metadata AS m ("userId",key,value) VALUES ($1,$2,$3::jsonb)
 ON CONFLICT ("userId",key) DO UPDATE SET value=m.value || EXCLUDED.value
 WHERE NOT $4::boolean AND NOT (m.value @> EXCLUDED.value)`, user, "fork-browse:"+scope, data, initial)
	return err
}
