package postgres

import (
	"context"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

// 每账号一行。下发过不等于看过，只有主动请求漫游的起点会影响兴趣。
// 原子截取最近 10 批下发和 12 次点选，避免并发设备覆盖彼此的记录。
const storyHistoryKey = "fork-explore:recent-v1"

const saveStoryHistory = `INSERT INTO user_metadata AS m ("userId",key,value)
 VALUES ($1,'` + storyHistoryKey + `',jsonb_build_object(
 'sent',jsonb_build_array(to_jsonb($2::text[])),
 'opened',CASE WHEN $3::text='' THEN '[]'::jsonb ELSE jsonb_build_array($3::text) END))
 ON CONFLICT ("userId",key) DO UPDATE SET value=jsonb_build_object(
 'sent',jsonb_path_query_array((excluded.value->'sent')||(m.value->'sent'),'$[0 to 9]'),
 'opened',jsonb_path_query_array((excluded.value->'opened')||(m.value->'opened'),'$[0 to 11]'))`

func (s *MediaStore) rememberStories(ctx context.Context, owner, anchor string, stories []domain.ExploreStory) error {
	var ids []string
	if anchor != "" && len(stories) == 0 {
		ids = append(ids, anchor)
	}
	for _, story := range stories {
		for _, photo := range story.Photos {
			ids = append(ids, photo.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	_, err := s.pool.Exec(ctx, saveStoryHistory, owner, ids, anchor)
	return err
}
