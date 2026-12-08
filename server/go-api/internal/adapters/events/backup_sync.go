package events

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
)

// backupSyncScript 原子比较能力并更新180秒TTL；续租不得抢回过期/已转移的租约。
// key仅含服务端鉴权账号，value仅含本轮随机token；不保存设备名、照片身份或凭据。
var backupSyncScript = redis.NewScript(`
local current = redis.call('GET', KEYS[1])
if ARGV[2] == 'release' then
  if current == ARGV[1] then redis.call('DEL', KEYS[1]); return 1 end
  return 0
end
if current == ARGV[1] or (not current and ARGV[2] == 'acquire') then
  redis.call('SET', KEYS[1], ARGV[1], 'PX', 180000)
  return 1
end
return 0
`)

// BackupSyncLease 使用ConfigBus既有Redis连接原子处理账号租约；未知动作/空身份拒绝，故障返回错误。
func (b *ConfigBus) BackupSyncLease(ctx context.Context, userID, token, action string) (bool, error) {
	if userID == "" || token == "" || (action != "acquire" && action != "renew" && action != "release") {
		return false, errors.New("invalid backup sync lease command")
	}
	result, err := backupSyncScript.Run(ctx, b.client, []string{"unimich:backup-sync:v1:" + userID}, token, action).Int()
	return result == 1, err
}
