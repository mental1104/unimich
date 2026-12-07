package application

import (
	"context"
	"errors"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// missingRotateStore 只提供明确缺失的所属Key，其他存储访问均属于测试错误。
type missingRotateStore struct{ ports.IdentityStore }

// APIKey 在给定ctx/用户/id下返回无行，与原rotate的findOrFail分支一致。
func (missingRotateStore) APIKey(context.Context, string, string) (domain.APIKey, error) {
	return domain.APIKey{}, ports.ErrNotFound
}

// TestMissingRotateOriginalMessage 保留上游findOrFail对原文字再次追加not found的可观察行为。
func TestMissingRotateOriginalMessage(t *testing.T) {
	service := NewIdentity(missingRotateStore{}, nil, nil, nil)
	actor := domain.Actor{User: domain.User{ID: "fixture"}, Key: &domain.APIKey{Permissions: []string{"apiKey.rotate"}}}
	_, _, err := service.RotateKey(context.Background(), actor, "missing")
	var fault *domain.Fault
	if !errors.As(err, &fault) || fault.Kind != domain.Invalid || fault.Message != "API Key not found not found" {
		t.Fatalf("unexpected missing-key error: %v", err)
	}
}

// TestMissingKeyUpdatePrecedesGrantChallenge 验证不存在/非本人Key先返回所属查询结果，不用权限上限或空更新错误替代；拒绝路径不得写存储。
func TestMissingKeyUpdatePrecedesGrantChallenge(t *testing.T) {
	service := NewIdentity(missingRotateStore{}, nil, nil, nil)
	actor := domain.Actor{User: domain.User{ID: "fixture-owner"}, Key: &domain.APIKey{Permissions: []string{"apiKey.update"}}}
	for _, patch := range []domain.APIKeyPatch{{Permissions: []string{"all"}}, {}} {
		_, err := service.UpdateKey(context.Background(), actor, "missing", patch)
		if !errors.Is(err, ports.ErrNotFound) {
			t.Fatalf("Missing ownership must precede update challenge: %v", err)
		}
	}
}

// TestEmptyProfileUpdateDoesNotWrite 验证被DTO剥离后没有更新字段时，不发生SQL写入或误返回成功。
func TestEmptyProfileUpdateDoesNotWrite(t *testing.T) {
	service := NewIdentity(nil, nil, nil, nil)
	actor := domain.Actor{User: domain.User{ID: "fixture"}, Key: &domain.APIKey{Permissions: []string{"user.update"}}}
	_, err := service.UpdateProfile(context.Background(), actor, ProfileChange{})
	var fault *domain.Fault
	if err == nil || errors.As(err, &fault) {
		t.Fatalf("empty update must use original server-error path: %v", err)
	}
}

// TestPasswordLogoutPreventsAutomaticRelaunch 验证非OAuth退出使用原LOGIN_URL，避免网页退出后立即自动登录。
func TestPasswordLogoutPreventsAutomaticRelaunch(t *testing.T) {
	service := &OAuth{}
	for _, kind := range []string{"", "password"} {
		url, err := service.LogoutRedirect(context.Background(), kind, nil)
		if err != nil || url != "/auth/login?autoLaunch=0" {
			t.Fatalf("logout redirect=%q error=%v", url, err)
		}
	}
}
