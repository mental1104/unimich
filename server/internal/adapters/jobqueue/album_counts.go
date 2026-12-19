package jobqueue

import (
	"context"
	"strings"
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

// 空字符串表示未命中。独立版本前缀避免与旧整型计数和媒体标记冲突。
func (s *SearchCache) ReadAlbumSnapshot(ctx context.Context, key string) string {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	return s.client.Get(ctx, s.prefix+"album-count:v3:"+key).Val()
}

// 并发回填只能替换自己读到的版本，慢查询不得覆盖已更新的快照。
func (s *SearchCache) CompareAlbumSnapshot(ctx context.Context, key, before, after string) {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	ttl := 900
	if strings.HasPrefix(key, "presence:") {
		ttl = 7 * 24 * 3600
	}
	_ = s.client.Eval(ctx, `
 if (redis.call('GET',KEYS[1]) or '') == ARGV[1] then
   return redis.call('SET',KEYS[1],ARGV[2],'EX',ARGV[3])
 end
 return 0`, []string{s.prefix + "album-count:v3:" + key}, before, after, ttl).Err()
}

func (s *SearchCache) AlbumCacheAvailable(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	return s.client.Ping(ctx).Err() == nil
}
