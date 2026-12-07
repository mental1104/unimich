package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// statePermissionStore 只实现偏好/引导所需持久化，未授权路径不得触及任何存储方法。
type statePermissionStore struct {
	ports.IdentityStore
	touched int
}

// UserByID 返回当前测试用户，并记录真实存储访问次数。
func (s *statePermissionStore) UserByID(_ context.Context, id string) (domain.User, error) {
	s.touched++
	return domain.User{ID: id}, nil
}

// UserIncludingDeleted 与读取偏好原路径一致，返回所属测试用户。
func (s *statePermissionStore) UserIncludingDeleted(ctx context.Context, id string) (domain.User, error) {
	return s.UserByID(ctx, id)
}

// UserMetadata 返回空的本人元数据，调用方应使用默认偏好与未引导状态。
func (s *statePermissionStore) UserMetadata(context.Context, string) ([]domain.Metadata, error) {
	s.touched++
	return nil, nil
}

// PutMetadata 记录已授权写入，不在单测中引入数据库或其他身份状态。
func (s *statePermissionStore) PutMetadata(context.Context, string, string, json.RawMessage) error {
	s.touched++
	return nil
}

// DeleteMetadata 记录已授权删除，删除权限不得由更新权限替代。
func (s *statePermissionStore) DeleteMetadata(context.Context, string, string) error {
	s.touched++
	return nil
}

// TestPersonalStateIndependentScopes 验证正确最小scope可用、其他scope在存储前拒绝，防止通用user.read/update扩大权限。
func TestPersonalStateIndependentScopes(t *testing.T) {
	ctx := context.Background()
	value := true
	tests := []struct {
		name, scope string
		call        func(*Identity, domain.Actor) error
	}{
		{"preferences-read", "userPreference.read", func(s *Identity, a domain.Actor) error { _, e := s.Preferences(ctx, a, a.User.ID, false); return e }},
		{"preferences-update", "userPreference.update", func(s *Identity, a domain.Actor) error {
			_, e := s.UpdatePreferences(ctx, a, a.User.ID, false, domain.PreferencesPatch{})
			return e
		}},
		{"onboarding-read", "userOnboarding.read", func(s *Identity, a domain.Actor) error { _, e := s.Onboarding(ctx, a); return e }},
		{"onboarding-update", "userOnboarding.update", func(s *Identity, a domain.Actor) error { return s.SetOnboarding(ctx, a, &value) }},
		{"onboarding-delete", "userOnboarding.delete", func(s *Identity, a domain.Actor) error { return s.SetOnboarding(ctx, a, nil) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, scope := range []string{"user.read", "user.update", "userPreference.read", "userPreference.update", "userOnboarding.read", "userOnboarding.update", "userOnboarding.delete"} {
				store := &statePermissionStore{}
				service := NewIdentity(store, nil, nil, nil)
				actor := domain.Actor{User: domain.User{ID: "fixture"}, Key: &domain.APIKey{Permissions: []string{scope}}}
				err := test.call(service, actor)
				if scope == test.scope {
					if err != nil || store.touched == 0 {
						t.Fatalf("correct scope rejected: %v", err)
					}
					continue
				}
				var fault *domain.Fault
				if !errors.As(err, &fault) || fault.Kind != domain.Forbidden || fault.Message != "Missing required permission: "+test.scope || store.touched != 0 {
					t.Fatalf("scope=%s error=%v storageCalls=%d", scope, err, store.touched)
				}
			}
		})
	}
}
