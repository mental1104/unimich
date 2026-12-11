package jobqueue

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/redis/go-redis/v9"
	"strconv"
	"strings"
	"time"
)

// SearchCache 只使用unimich:search:v2命名空间，不触碰BullMQ、用户会话或配置缓存。
// 会话TTL固定10分钟；单会话最多110万ID，总结果最多220万ID，满额明确失败而不截断。
type SearchCache struct {
	client *redis.Client
	prefix string
}

func NewSearchCache(addr, user, password string, db int) *SearchCache {
	return &SearchCache{client: redis.NewClient(&redis.Options{Addr: addr, Username: user, Password: password, DB: db, PoolSize: 4, MaxRetries: 1, DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second, ContextTimeoutEnabled: true}), prefix: "unimich:search:v2:"}
}
func (s *SearchCache) Close() error { return s.client.Close() }
func (s *SearchCache) keys(id string) []string {
	return []string{s.prefix + id + ":meta", s.prefix + id + ":ids", s.prefix + id + ":lease", s.prefix + "counts"}
}
func validSearchID(id string) bool { return len(id) == 36 && !strings.ContainsAny(id, ":{}\r\n") }
func (s *SearchCache) Create(ctx context.Context, j domain.UnifiedSession) error {
	if !validSearchID(j.ID) {
		return errors.New("invalid search session")
	}
	raw, e := json.Marshal(j)
	if e != nil {
		return e
	}
	keys := append(s.keys(j.ID), s.prefix+"sessions", s.prefix+"owner:"+j.Owner)
	_, e = s.client.Eval(ctx, `
 local clock=redis.call('TIME');local now=tonumber(clock[1])+tonumber(clock[2])/1000000
 if redis.call('EXISTS',KEYS[1])==1 then
  if redis.call('HGET',KEYS[1],'record')==ARGV[1] then return 1 end
  return redis.error_reply('search session already exists')
 end
 redis.call('ZREMRANGEBYSCORE',KEYS[5],'-inf',now)
 redis.call('ZREMRANGEBYSCORE',KEYS[6],'-inf',now)
 if redis.call('ZCARD',KEYS[6])>=4 then
  local old=redis.call('ZRANGE',KEYS[6],0,0)[1]
  redis.call('UNLINK',ARGV[3]..old..':meta',ARGV[3]..old..':ids',ARGV[3]..old..':lease',ARGV[3]..old..':seen')
  redis.call('ZREM',KEYS[4],old);redis.call('ZREM',KEYS[5],old);redis.call('ZREM',KEYS[6],old)
 end
 if redis.call('ZCARD',KEYS[5])>=32 then return redis.error_reply('search session capacity exceeded') end
 if redis.call('EXISTS',KEYS[1])==1 then return redis.error_reply('search session already exists') end
 redis.call('HSET',KEYS[1],'record',ARGV[1],'status','pending')
 redis.call('EXPIRE',KEYS[1],600)
 redis.call('ZADD',KEYS[5],now+600,ARGV[2]);redis.call('EXPIRE',KEYS[5],600)
 redis.call('ZADD',KEYS[6],now+600,ARGV[2]);redis.call('EXPIRE',KEYS[6],600)
 return 1`, keys, string(raw), j.ID, s.prefix).Result()
	return e
}
func (s *SearchCache) Load(ctx context.Context, id string) (*domain.UnifiedSession, error) {
	if !validSearchID(id) {
		return nil, nil
	}
	values, e := s.client.HMGet(ctx, s.keys(id)[0], "record", "status", "candidates", "complete", "published").Result()
	if e != nil {
		return nil, e
	}
	if values[0] == nil || values[1] == nil {
		return nil, nil
	}
	var j domain.UnifiedSession
	if e = json.Unmarshal([]byte(values[0].(string)), &j); e != nil {
		return nil, e
	}
	j.Status = values[1].(string)
	if values[2] != nil {
		j.Candidates, _ = strconv.ParseInt(values[2].(string), 10, 64)
	}
	j.Complete = values[3] == "1"
	if values[4] != nil {
		j.Published, _ = strconv.ParseInt(values[4].(string), 10, 64)
	}
	return &j, nil
}
func (s *SearchCache) Claim(ctx context.Context, id, lease string, expected int64) (bool, error) {
	n, e := s.client.Eval(ctx, `
 if redis.call('EXISTS',KEYS[1])==0 then return 0 end
 if redis.call('GET',KEYS[3])==ARGV[1] then return 1 end
 if tonumber(redis.call('HGET',KEYS[1],'candidates') or '0')~=tonumber(ARGV[3]) or redis.call('HGET',KEYS[1],'complete')=='1' then return 0 end
 local state=redis.call('HGET',KEYS[1],'status')
 if state~='pending' and state~='failed' and state~='ready' then return 0 end
 if not redis.call('SET',KEYS[3],ARGV[1],'NX','PX',30000) then return 0 end

 redis.call('HSET',KEYS[1],'status','pending');return 1`, s.keys(id), lease, id, expected).Int()
	return n == 1, e
}
func (s *SearchCache) Renew(ctx context.Context, id, lease string) (bool, error) {
	n, e := s.client.Eval(ctx, `
 if redis.call('EXISTS',KEYS[1])==0 or redis.call('GET',KEYS[3])~=ARGV[1] then return 0 end
 redis.call('PEXPIRE',KEYS[3],30000);return 1`, s.keys(id), lease).Int()
	return n == 1, e
}
func (s *SearchCache) Append(ctx context.Context, id, lease string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > 256 {
		return errors.New("search batch too large")
	}
	args := []any{lease, id, s.prefix}
	for _, assetID := range ids {
		packed, err := hex.DecodeString(strings.ReplaceAll(assetID, "-", ""))
		if err != nil || len(packed) != 16 {
			return errors.New("invalid search asset identifier")
		}
		args = append(args, packed)
	}
	_, e := s.client.Eval(ctx, `
 local ttl=redis.call('PTTL',KEYS[1])
 if ttl<=0 or redis.call('GET',KEYS[3])~=ARGV[1] then return redis.error_reply('search lease expired') end
 local count=redis.call('LLEN',KEYS[2]);local unique={};local inbatch={}
 for i=4,#ARGV do if not inbatch[ARGV[i]] and redis.call('SISMEMBER',KEYS[5],ARGV[i])==0 then table.insert(unique,ARGV[i]);inbatch[ARGV[i]]=true end end
 local added=#unique;if added==0 then return 1 end
 if count+added>1100000 then return redis.error_reply('search result capacity exceeded') end
 local total=0;local counts=redis.call('ZRANGE',KEYS[4],0,-1,'WITHSCORES')
 for i=1,#counts,2 do
  if redis.call('EXISTS',ARGV[3]..counts[i]..':meta')==1 then total=total+tonumber(counts[i+1]) else redis.call('ZREM',KEYS[4],counts[i]) end
 end
 if total+added>2200000 then return redis.error_reply('search cache capacity exceeded') end
 redis.call('RPUSH',KEYS[2],unpack(unique));redis.call('SADD',KEYS[5],unpack(unique));redis.call('PEXPIRE',KEYS[5],ttl)
 redis.call('PEXPIRE',KEYS[2],ttl)
 redis.call('ZADD',KEYS[4],count+added,ARGV[2]);redis.call('EXPIRE',KEYS[4],600)
 return 1`, append(s.keys(id), s.prefix+id+":seen"), args...).Result()
	return e
}
func (s *SearchCache) Finish(ctx context.Context, id, lease, status string) error {
	_, e := s.client.Eval(ctx, `
 if redis.call('EXISTS',KEYS[1])==0 or redis.call('GET',KEYS[3])~=ARGV[1] then return 0 end
 redis.call('HSET',KEYS[1],'status',ARGV[2]);redis.call('DEL',KEYS[3])

 return 1`, s.keys(id), lease, status, id).Result()
	return e
}
func (s *SearchCache) Advance(ctx context.Context, id, lease string, candidates int64, complete bool) error {
	done := "0"
	if complete {
		done = "1"
	}
	_, e := s.client.Eval(ctx, `if redis.call('EXISTS',KEYS[1])==0 or redis.call('GET',KEYS[3])~=ARGV[1] then return 0 end
 redis.call('HSET',KEYS[1],'candidates',ARGV[2],'complete',ARGV[3],'published',redis.call('LLEN',KEYS[2]),'status','ready');redis.call('DEL',KEYS[3]);return 1`, s.keys(id), lease, candidates, done).Result()
	return e
}
func (s *SearchCache) Read(ctx context.Context, id string, offset, size int64) ([]string, error) {
	if offset < 0 || size < 1 || size > 101 {
		return nil, errors.New("invalid search range")
	}
	// 同一脚本检查meta及列表，防止TTL正好到期被错误当作空结果。
	value, e := s.client.Eval(ctx, `
 if redis.call('EXISTS',KEYS[1])==0 then return redis.error_reply('search expired') end
 return redis.call('LRANGE',KEYS[2],ARGV[1],ARGV[2])`, s.keys(id), offset, offset+size-1).StringSlice()
	if e != nil {
		if e.Error() == "search expired" {
			return nil, &domain.Fault{Kind: domain.Conflict, Message: "Search expired; start a new search"}
		}
		return nil, e
	}
	ids := make([]string, 0, len(value))
	for _, packed := range value {
		if len(packed) != 16 {
			return nil, errors.New("invalid cached search identifier")
		}
		id := hex.EncodeToString([]byte(packed))
		ids = append(ids, id[:8]+"-"+id[8:12]+"-"+id[12:16]+"-"+id[16:20]+"-"+id[20:])
	}
	return ids, nil
}
func (s *SearchCache) Delete(ctx context.Context, id string) error {
	keys := s.keys(id)
	_, e := s.client.Eval(ctx, `local raw=redis.call('HGET',KEYS[1],'record');if raw then local record=cjson.decode(raw);redis.call('ZREM',ARGV[2]..'owner:'..record.Owner,ARGV[1]) end;redis.call('ZREM',ARGV[2]..'sessions',ARGV[1]);redis.call('UNLINK',KEYS[1],KEYS[2],KEYS[3],ARGV[2]..ARGV[1]..':seen');redis.call('ZREM',KEYS[4],ARGV[1]);return 1`, keys, id, s.prefix).Result()
	return e
}
