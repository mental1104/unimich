package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// AlbumCategories 管理个人相簿分类，虚拟默认分组不创建实体记录。
type AlbumCategories struct{ store ports.AlbumCategoryStore }

// NewAlbumCategories 绑定 store，不回填旧相簿或共享用户的分类。
func NewAlbumCategories(store ports.AlbumCategoryStore) *AlbumCategories {
	return &AlbumCategories{store: store}
}

// State 在 ctx 下返回 actor 的目录，跨用户目录不自动继承。
func (s *AlbumCategories) State(ctx context.Context, actor domain.Actor) (domain.AlbumCategoryState, error) {
	return s.store.AlbumCategoryState(ctx, actor.User.ID)
}

// Save 在 ctx 下为 actor 创建或改名 id/name，保留默认名禁止、重名 409 与不存在 404 的顺序。
func (s *AlbumCategories) Save(ctx context.Context, actor domain.Actor, id, name string) (domain.AlbumCategory, error) {
	if name == "默认" {
		return domain.AlbumCategory{}, fault(domain.Invalid, "Default album category is virtual")
	}
	value, e := s.store.SaveAlbumCategory(ctx, actor.User.ID, id, name)
	if errors.Is(e, ports.ErrAlbumCategoryConflict) {
		e = fault(domain.Conflict, "Album category name already exists")
	}
	if errors.Is(e, ports.ErrNotFound) {
		e = fault(domain.Missing, "Album category not found")
	}
	return value, e
}

// Delete 在 ctx 下删除 actor 的 id，原 FK 将分组归属恢复默认，不删除媒体。
func (s *AlbumCategories) Delete(ctx context.Context, actor domain.Actor, id string) error {
	ok, e := s.store.DeleteAlbumCategory(ctx, actor.User.ID, id)
	if errors.Is(e, ports.ErrAlbumCategoryConflict) {
		return fault(domain.Conflict, "Album group name already exists in target category")
	}
	if e != nil {
		return e
	}
	if !ok {
		return fault(domain.Missing, "Album category not found")
	}
	return nil
}

// Assign 在 ctx 下为 actor 的可见 groupName 设 categoryID；无权或不存在一律返回原 404。
func (s *AlbumCategories) Assign(ctx context.Context, actor domain.Actor, groupName string, categoryID *string, displayName *string) error {
	ok, e := s.store.AssignAlbumCategory(ctx, actor.User.ID, groupName, categoryID, displayName)
	if errors.Is(e, ports.ErrAlbumCategoryConflict) {
		return fault(domain.Conflict, "Album group name already exists in target category")
	}
	if e != nil {
		return e
	}
	if !ok {
		return fault(domain.Missing, "Album group or category not found")
	}
	return nil
}

func (s *AlbumCategories) SetTimelineExclusion(ctx context.Context, actor domain.Actor, key string, enabled bool) error {
	ok, err := s.store.SetTimelineExclusion(ctx, actor.User.ID, key, enabled)
	if err == nil && !ok {
		return fault(domain.Missing, "Album not found")
	}
	return err
}

// SetAlbumHeading 只修改个人排列，成员不存在、不可见或已移出时均拒绝整批。
func (s *AlbumCategories) SetAlbumHeading(ctx context.Context, actor domain.Actor, group string, keys []string, heading string) error {
	ok, err := s.store.SetAlbumHeading(ctx, actor.User.ID, group, keys, heading)
	if err == nil && !ok {
		return fault(domain.Missing, "Album group or member not found")
	}
	return err
}

func (s *AlbumCategories) SetAlbumHeadingOrder(ctx context.Context, actor domain.Actor, group string, headings []string) error {
	ok, err := s.store.SetAlbumHeadingOrder(ctx, actor.User.ID, group, headings)
	if err == nil && !ok {
		return fault(domain.Missing, "Album group or heading not found")
	}
	return err
}
