package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// UserByOAuthSubject 在 ctx 下按原 subject 读取有效账号，并加载管理资料中的许可。
func (s *IdentityStore) UserByOAuthSubject(ctx context.Context, subject string) (domain.User, error) {
	row, e := s.queries.FindUserByOAuthSubject(ctx, &subject)
	return s.licensedUser(ctx, row, e)
}

// SetOAuthSubject 在 ctx 下只更新 userID 的原关联，nil 清空，返回含原许可的资料。
func (s *IdentityStore) SetOAuthSubject(ctx context.Context, userID string, subject *string) (domain.User, error) {
	row, e := s.queries.SetUserOAuthSubject(ctx, sqlcgen.SetUserOAuthSubjectParams{ID: userID, OauthId: subject})
	return s.licensedUser(ctx, row, e)
}

// CreateOAuthUser 按原非事务顺序创建群组和无密码账号，input 已在应用检查 email/admin；失败不伪造回滚。
func (s *IdentityStore) CreateOAuthUser(ctx context.Context, input domain.OAuthNewUser) (domain.User, error) {
	cluster, e := s.queries.CreateOAuthCluster(ctx)
	if e != nil {
		return domain.User{}, e
	}
	row, e := s.queries.CreateOAuthUser(ctx, sqlcgen.CreateOAuthUserParams{Email: input.Email, Name: input.Name, OauthId: &input.Subject, IsAdmin: input.Admin, QuotaSizeInBytes: input.Quota, StorageLabel: input.StorageLabel, ClusterGroupId: cluster})
	return s.licensedUser(ctx, row, e)
}

// CreateOAuthSession 在 ctx 下保存 input 的真实会话哈希和提供方关联，返回不含令牌的领域会话。
func (s *IdentityStore) CreateOAuthSession(ctx context.Context, input domain.OAuthSessionInput) (domain.Session, error) {
	row, e := s.queries.CreateOAuthSession(ctx, sqlcgen.CreateOAuthSessionParams{Token: input.Hash, UserId: input.UserID, DeviceOS: input.DeviceOS, DeviceType: input.DeviceType, AppVersion: input.AppVersion, OauthSid: input.SID, OauthBearerToken: input.IDToken})
	return sessionModel(row), e
}

// SetSessionOAuth 在 ctx 下更新 sessionID 的 sid/idToken，nil 与未提供在此端口均为原 SQL null。
func (s *IdentityStore) SetSessionOAuth(ctx context.Context, sessionID string, sid, idToken *string) error {
	return s.queries.SetSessionOAuth(ctx, sqlcgen.SetSessionOAuthParams{ID: sessionID, OauthSid: sid, OauthBearerToken: idToken})
}

// InvalidateOAuthSessions 在 ctx 下按原 subject/sid 范围删除并返回 IDs，不允许空条件删除所有用户会话。
func (s *IdentityStore) InvalidateOAuthSessions(ctx context.Context, subject, sid string) ([]string, error) {
	return s.queries.InvalidateOAuthSessions(ctx, sqlcgen.InvalidateOAuthSessionsParams{Subject: subject, Sid: sid})
}

// OAuthSessionToken 在 ctx 下读取退出前的 id token；会话已缺失与 SQL null 都返回 nil。
func (s *IdentityStore) OAuthSessionToken(ctx context.Context, id string) (*string, error) {
	value, e := s.queries.ReadOAuthSessionToken(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	return value, e
}
