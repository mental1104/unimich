package jobqueue

import (
	"context"
	"time"
)

// 短超时避免缓存故障拖慢相册。旧版本的计数由 Redis 自动回收。
func (s *SearchCache) ReadAlbumCount(ctx context.Context, key string) (int64, bool) {
	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	n, err := s.client.Get(ctx, s.prefix+"album-count:"+key).Int64()
	return n, err == nil && n >= 0
}

func (s *SearchCache) WriteAlbumCount(ctx context.Context, key string, total int64) {
	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_ = s.client.Set(ctx, s.prefix+"album-count:"+key, total, 15*time.Minute).Err()
}
