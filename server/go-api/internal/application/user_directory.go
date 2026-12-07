package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// PublicUsers 在 ctx 下读取当前目录策略；actor 管理员可见全部有效账号，关闭公开时普通账号只返回本人。
func (s *Identity) PublicUsers(ctx context.Context, actor domain.Actor) ([]domain.User, error) {
	if e := s.Authorize(actor, "user.read", false); e != nil {
		return nil, e
	}
	public, e := s.directory.PublicUsersEnabled(ctx)
	if e != nil {
		return nil, e
	}
	if actor.User.IsAdmin || public {
		return s.store.ListUsers(ctx)
	}
	user, e := s.store.UserByID(ctx, actor.User.ID)
	if e != nil {
		return nil, userError(e)
	}
	return []domain.User{user}, nil
}

// PublicUser 在 ctx 下返回 id 的有效公开资料模型；actor 已认证且具备 user.read，公开目录开关不限制已知 ID 查询。
func (s *Identity) PublicUser(ctx context.Context, actor domain.Actor, id string) (domain.User, error) {
	if e := s.Authorize(actor, "user.read", false); e != nil {
		return domain.User{}, e
	}
	user, e := s.store.UserByID(ctx, id)
	return user, userError(e)
}

// UnlinkAllOAuthAccounts 在 ctx 下执行原全局解绑；actor 必须为管理员并持有精确 adminAuth.unlinkAll scope。
func (s *Identity) UnlinkAllOAuthAccounts(ctx context.Context, actor domain.Actor) error {
	if e := s.Authorize(actor, "adminAuth.unlinkAll", true); e != nil {
		return e
	}
	return s.store.UnlinkAllOAuthAccounts(ctx)
}
