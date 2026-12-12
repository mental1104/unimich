package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// Stacks 保留原主图合并、可见成员和仅所有者管理规则；不直接修改媒体文件。
type Stacks struct {
	store  ports.StackStore
	update *AssetUpdate
	events ports.StackEvents
}

// NewStacks 组合 store、既有资产修改权限和 events 用户房间通知；不拥有连接或 worker 生命周期。
func NewStacks(store ports.StackStore, update *AssetUpdate, events ports.StackEvents) *Stacks {
	return &Stacks{store: store, update: update, events: events}
}

// requireStacks 在 ctx 下检查 actor 对全部 ids 的原 permission，精确 UUID 集合比较先于任何写入。
func (s *Stacks) requireStacks(ctx context.Context, actor domain.Actor, ids []string, permission string) error {
	allowed, e := s.store.OwnedStackIDs(ctx, actor.User.ID, ids)
	if e != nil {
		return e
	}
	set := stringSet(allowed)
	for _, id := range ids {
		if !set[id] {
			return fault(domain.Invalid, "Not found or no "+permission+" access")
		}
	}
	return nil
}

// Search 在 ctx 下只返回 actor 的堆叠，可选 primary 为主资产过滤，不计算媒体共享访问。
func (s *Stacks) Search(ctx context.Context, actor domain.Actor, primary *string) ([]domain.StackView, error) {
	return s.store.SearchStacks(ctx, actor.User.ID, primary)
}

// Get 在 ctx 下按 actor 的 stack.read 权限返回 id 的详情。
func (s *Stacks) Get(ctx context.Context, actor domain.Actor, id string) (domain.StackView, error) {
	if e := s.requireStacks(ctx, actor, []string{id}, "stack.read"); e != nil {
		return domain.StackView{}, e
	}
	return s.store.Stack(ctx, id, true)
}

// Create 在 ctx 下先验证 actor 对 ids 的整批 asset.update 权限，再按首项主图创建/合并；重复输入不改成 unique 最小值校验。
func (s *Stacks) Create(ctx context.Context, actor domain.Actor, ids []string) (domain.StackView, error) {
	if e := s.update.requireMutable(ctx, actor, ids); e != nil {
		return domain.StackView{}, e
	}
	view, e := s.store.CreateStack(ctx, actor.User.ID, ids)
	if e != nil {
		return domain.StackView{}, e
	}
	if e = s.events.StacksChanged(ctx, actor.User.ID); e != nil {
		return domain.StackView{}, e
	}
	return view, nil
}

// Update 在 ctx 下修改 actor 的 id；primary 必须存在于原查询可见成员中，不能从其它组选图。
func (s *Stacks) Update(ctx context.Context, actor domain.Actor, id string, primary *string) (domain.StackView, error) {
	if e := s.requireStacks(ctx, actor, []string{id}, "stack.update"); e != nil {
		return domain.StackView{}, e
	}
	view, e := s.store.Stack(ctx, id, true)
	if e != nil {
		return domain.StackView{}, e
	}
	if primary != nil {
		found := false
		for _, member := range view.Members {
			if member.Asset.ID == *primary {
				found = true
				break
			}
		}
		if !found {
			return domain.StackView{}, fault(domain.Invalid, "Primary asset must be in the stack")
		}
	}
	updated, e := s.store.UpdateStack(ctx, id, primary)
	if e != nil {
		return domain.StackView{}, e
	}
	// 原空更新也发送 StackUpdate，不用字段差异去重改变客户端刷新行为。
	if e = s.events.StacksChanged(ctx, actor.User.ID); e != nil {
		return domain.StackView{}, e
	}
	return updated, nil
}

// Delete 在 ctx 下先验证 actor 对 ids 的整个批次，再解散堆叠；原片与资产行保留。
func (s *Stacks) Delete(ctx context.Context, actor domain.Actor, ids []string) error {
	if e := s.requireStacks(ctx, actor, ids, "stack.delete"); e != nil {
		return e
	}
	if e := s.store.DeleteStacks(ctx, ids); e != nil {
		return e
	}
	return s.events.StacksChanged(ctx, actor.User.ID)
}

// Remove 在 ctx 下按 actor 的 id 组权限移除 assetID；主图禁止移除，隐藏成员不额外要求资产 PIN。
func (s *Stacks) Remove(ctx context.Context, actor domain.Actor, id, assetID string) error {
	if e := s.requireStacks(ctx, actor, []string{id}, "stack.update"); e != nil {
		return e
	}
	member, e := s.store.StackMembership(ctx, assetID)
	if e != nil && !errors.Is(e, ports.ErrNotFound) {
		return e
	}
	if e != nil || member.StackID == nil || *member.StackID != id {
		return fault(domain.Invalid, "Asset not in stack")
	}
	if member.PrimaryID != nil && *member.PrimaryID == assetID {
		return fault(domain.Invalid, "Cannot remove stack's primary asset")
	}
	if e := s.store.RemoveStackMember(ctx, assetID); e != nil {
		return e
	}
	return s.events.StacksChanged(ctx, actor.User.ID)
}

// PreviewPhotoPairs 只预览当前账号的历史照片，不写入任务账本。
func (s *Stacks) PreviewPhotoPairs(ctx context.Context, actor domain.Actor, offset int) (domain.PhotoPairPreview, error) {
	return s.store.PreviewPhotoPairs(ctx, actor.User.ID, offset)
}

func (s *Stacks) ConfirmPhotoPair(ctx context.Context, actor domain.Actor, first, second string) error {
	if err := s.update.requireMutable(ctx, actor, []string{first, second}); err != nil {
		return err
	}
	id, err := s.store.ConfirmPhotoPair(ctx, actor.User.ID, first, second)
	if err != nil {
		return err
	}
	if id == "" {
		return fault(domain.Invalid, "Photo pair no longer available")
	}
	return s.events.StacksChanged(ctx, actor.User.ID)
}
