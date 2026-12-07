package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"time"
)

// Memories 仅实现 HTTP 回忆用例；生日/往年今日生成和定期清理继续由原 worker 执行。
type Memories struct{ store ports.MemoryStore }

// NewMemories 绑定 store，不改变原后台任务或触发器。
func NewMemories(store ports.MemoryStore) *Memories { return &Memories{store: store} }

// requireAccess 在 ctx 下检查 actor 对 id 的原 owner 权限，permission 仅用于源错误文本。
func (s *Memories) requireAccess(ctx context.Context, actor domain.Actor, id, permission string) error {
	ok, e := s.store.MemoryAccess(ctx, actor.User.ID, id)
	if e != nil {
		return e
	}
	if actor.SharedLink != nil || !ok {
		return fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	return nil
}

// memoryQueryClock 为 query 设置原本地墙钟时间并填充默认排序，不修改调用方对象。
func memoryQueryClock(query domain.MemoryQuery) domain.MemoryQuery {
	now := time.Now()
	query.LocalNow = time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), time.UTC)
	if query.Order == "" {
		query.Order = "desc"
	}
	return query
}

// List 在 ctx 下为 actor 搜索 query，按源在分页之后移除没有可见资产的回忆。
func (s *Memories) List(ctx context.Context, actor domain.Actor, query domain.MemoryQuery) ([]domain.Memory, error) {
	ids, e := s.store.MemoryIDs(ctx, actor.User.ID, memoryQueryClock(query))
	if e != nil {
		return nil, e
	}
	result := []domain.Memory{}
	for _, id := range ids {
		m, e := s.store.Memory(ctx, id, true)
		if e != nil {
			return nil, e
		}
		if len(m.Assets) > 0 {
			result = append(result, m)
		}
	}
	return result, nil
}

// Statistics 在 ctx 下统计 actor/query 的回忆记录，空成员同样计数，不应用分页或 id。
func (s *Memories) Statistics(ctx context.Context, actor domain.Actor, query domain.MemoryQuery) (int64, error) {
	return s.store.MemoryStatistics(ctx, actor.User.ID, memoryQueryClock(query))
}

// Get 在 ctx 下确认 actor 对 id 可读后加载详情，列表专用隐藏人物规则不应用。
func (s *Memories) Get(ctx context.Context, actor domain.Actor, id string) (domain.Memory, error) {
	if e := s.requireAccess(ctx, actor, id, "memory.read"); e != nil {
		return domain.Memory{}, e
	}
	return s.store.Memory(ctx, id, false)
}

// Create 在 ctx 下保存 actor 的 input，按原 asset.update 权限静默过滤且去重新建成员。
func (s *Memories) Create(ctx context.Context, actor domain.Actor, input domain.MemoryCreate) (domain.Memory, error) {
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	ids, e := s.store.MutableAssetIDs(ctx, actor.User.ID, input.AssetIDs, elevated)
	if e != nil {
		return domain.Memory{}, e
	}
	input.AssetIDs = ids
	return s.store.CreateMemory(ctx, actor.User.ID, input)
}

// Update 在 ctx 下确认 actor 是 id owner 后应用 patch，更新时间由原数据库触发器维护。
func (s *Memories) Update(ctx context.Context, actor domain.Actor, id string, patch domain.MemoryPatch) (domain.Memory, error) {
	if e := s.requireAccess(ctx, actor, id, "memory.update"); e != nil {
		return domain.Memory{}, e
	}
	return s.store.UpdateMemory(ctx, id, patch)
}

// Remove 在 ctx 下确认 actor 可删除 id，仅删除回忆及关联，不改变资产。
func (s *Memories) Remove(ctx context.Context, actor domain.Actor, id string) error {
	if e := s.requireAccess(ctx, actor, id, "memory.delete"); e != nil {
		return e
	}
	return s.store.DeleteMemory(ctx, id)
}

// Assets 在 ctx 下按原逐项规则为 actor 的 id 增删 ids；add 决定权限、重复与不存在错误。
func (s *Memories) Assets(ctx context.Context, actor domain.Actor, id string, ids []string, add bool) ([]domain.BulkIDResult, error) {
	permission := "memory.update"
	if add {
		permission = "memory.read"
	}
	if e := s.requireAccess(ctx, actor, id, permission); e != nil {
		return nil, e
	}
	existing, e := s.store.MemoryAssetIDs(ctx, id, ids)
	if e != nil {
		return nil, e
	}
	present := stringSet(existing)
	allowed := map[string]bool{}
	if add {
		pending := []string{}
		for _, assetID := range ids {
			if !present[assetID] {
				pending = append(pending, assetID)
			}
		}
		elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
		values, e := s.store.MutableAssetIDs(ctx, actor.User.ID, pending, elevated)
		if e != nil {
			return nil, e
		}
		allowed = stringSet(values)
	}
	result := make([]domain.BulkIDResult, 0, len(ids))
	changed := []string{}
	for _, assetID := range ids {
		item := domain.BulkIDResult{ID: assetID}
		if add {
			switch {
			case present[assetID]:
				item.Error = "duplicate"
			case !allowed[assetID]:
				item.Error = "no_permission"
			default:
				item.Success = true
				present[assetID] = true
			}
		} else {
			if !present[assetID] {
				item.Error = "not_found"
			} else {
				item.Success = true
				delete(present, assetID)
			}
		}
		if item.Success {
			changed = append(changed, assetID)
		}
		result = append(result, item)
	}
	if e = s.store.ChangeMemoryAssets(ctx, id, changed, add); e != nil {
		return nil, e
	}
	return result, nil
}
