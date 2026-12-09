package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
)

// userDeletionCancelProbe 在选定阶段完成后取消上下文，验证后续目录/数据库/通知不会继续执行。
type userDeletionCancelProbe struct {
	cancel context.CancelFunc
	at     string
	calls  []string
	user   ports.WorkerDeletingUser
}

// record 记录当前 stage，匹配 at 时取消；不模拟数据库或文件已回滚。
func (p *userDeletionCancelProbe) record(stage string) {
	p.calls = append(p.calls, stage)
	if stage == p.at {
		p.cancel()
	}
}

// WorkerUserDeleteDays 返回 7 天等待，ctx 取消由应用进入/阶段守卫检查。
func (p *userDeletionCancelProbe) WorkerUserDeleteDays(context.Context) (int, error) { return 7, nil }

// WorkerDeletingUser 返回 id 对应的合成快照；只用于强制删除路径的取消测试。
func (p *userDeletionCancelProbe) WorkerDeletingUser(_ context.Context, id string) (*ports.WorkerDeletingUser, error) {
	return &p.user, nil
}

// RemoveWorkerUserFolder 记录 folder 阶段；故意返回 nil，以检验应用主动观察 ctx，而非依赖端口错误。
func (p *userDeletionCancelProbe) RemoveWorkerUserFolder(_ context.Context, _ ports.WorkerDeletingUser, folder ports.WorkerUserFolder) error {
	p.record(string(folder))
	return nil
}

// DeleteWorkerUserAlbums 记录 id 的相册删除阶段，不接触真实数据。
func (p *userDeletionCancelProbe) DeleteWorkerUserAlbums(_ context.Context, id string) error {
	p.record("albums")
	return nil
}

// DeleteWorkerUser 记录 id 的用户删除阶段，不接触真实数据。
func (p *userDeletionCancelProbe) DeleteWorkerUser(_ context.Context, id string) error {
	p.record("user")
	return nil
}

// NotifyWorkerUserDeleted 记录 id 的广播阶段，不创建 Redis 连接。
func (p *userDeletionCancelProbe) NotifyWorkerUserDeleted(_ context.Context, id string) error {
	p.record("notify")
	return nil
}

// TestWorkerUserDeletionCancellation 的 t 核验每个不可逆阶段结束后取消，后续操作均停止。
func TestWorkerUserDeletionCancellation(t *testing.T) {
	stages := []string{"library", "upload", "profile", "thumbs", "encoded-video", "albums", "user"}
	for index, stage := range stages {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			probe := &userDeletionCancelProbe{cancel: cancel, at: stage, user: ports.WorkerDeletingUser{ID: "fixture-user"}}
			service := NewWorkerUserDeletion(probe, probe, probe, probe, time.Now)
			_, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "UserDelete", Data: json.RawMessage(`{"id":"fixture-user","force":true}`)})
			if !errors.Is(err, context.Canceled) || len(probe.calls) != index+1 {
				t.Fatalf("Cancellation crossed boundary: %v %v", probe.calls, err)
			}
		})
	}
	service := NewWorkerUserDeletion(nil, nil, nil, nil, nil)
	for _, job := range []ports.QueuedJob{{Queue: "other", Name: "UserDelete"}, {Queue: "backgroundTask", Name: "FileDelete"}} {
		if _, err := service.HandleWorkerJob(context.Background(), job); err == nil {
			t.Fatal("Unsupported job accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "UserDelete"}); !errors.Is(err, context.Canceled) {
		t.Fatal("Early cancellation lost")
	}
}
