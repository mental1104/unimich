package ports

import "context"

// BackupSyncLeases 仅协调同一账号的备份执行；token为每轮随机能力，不返回给其他设备。
// acquire可幂等重试，renew不复活过期租约，release不得删除另一轮持有者。
type BackupSyncLeases interface {
	BackupSyncLease(ctx context.Context, userID, token, action string) (bool, error)
}
