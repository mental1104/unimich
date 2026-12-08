package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// BackupSync 将已认证账号绑定到短期备份租约；不允许共享链接或请求体指定别人的账号。
type BackupSync struct{ leases ports.BackupSyncLeases }

// NewBackupSync 注入跨进程原子租约适配器；不更改官方上传协议或媒体数据。
func NewBackupSync(leases ports.BackupSyncLeases) *BackupSync { return &BackupSync{leases: leases} }

// Command 校验每轮随机UUID token及动作，返回当前能力是否持有租约；错误不默认为许可。
func (s *BackupSync) Command(ctx context.Context, actor domain.Actor, token, action string) (bool, error) {
	if actor.SharedLink != nil || actor.User.ID == "" {
		return false, fault(domain.Forbidden, "Account required")
	}
	if !domain.ValidSceneUUID(token) || (action != "acquire" && action != "renew" && action != "release") {
		return false, fault(domain.Invalid, "Invalid backup sync lease command")
	}
	return s.leases.BackupSyncLease(ctx, actor.User.ID, token, action)
}
