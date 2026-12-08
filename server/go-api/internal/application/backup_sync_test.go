package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"testing"
)

// syncLeaseStub 只记录鉴权传入的账号；模拟Redis故障不允许业务层返回许可。
type syncLeaseStub struct {
	user string
	err  error
}

// BackupSyncLease 捕获账号并返回注入错误，不涉及真实连接。
func (s *syncLeaseStub) BackupSyncLease(_ context.Context, user, _, _ string) (bool, error) {
	s.user = user
	return s.err == nil, s.err
}

// TestBackupSyncAuthorization 覆盖共享链接拒绝、非法命令、账号来源与Redis错误传播。
func TestBackupSyncAuthorization(t *testing.T) {
	ctx := context.Background()
	stub := &syncLeaseStub{}
	service := NewBackupSync(stub)
	actor := domain.Actor{User: domain.User{ID: domain.NewFutoUUID()}}
	token := domain.NewFutoUUID()
	if held, e := service.Command(ctx, actor, token, "acquire"); e != nil || !held || stub.user != actor.User.ID {
		t.Fatal("authenticated account not used", e)
	}
	stub.user = ""
	for _, input := range [][2]string{{"invalid", "acquire"}, {token, "steal"}} {
		if _, e := service.Command(ctx, actor, input[0], input[1]); e == nil || stub.user != "" {
			t.Fatal("invalid command reached store")
		}
	}
	actor.SharedLink = &domain.SharedLink{}
	if _, e := service.Command(ctx, actor, token, "acquire"); e == nil || stub.user != "" {
		t.Fatal("shared link obtained lease")
	}
	actor.SharedLink = nil
	stub.err = errors.New("synthetic Redis outage")
	if held, e := service.Command(ctx, actor, token, "acquire"); held || !errors.Is(e, stub.err) {
		t.Fatal("Redis outage granted permission")
	}
}
