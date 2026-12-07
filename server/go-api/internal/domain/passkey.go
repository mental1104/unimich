package domain

import "time"

// Passkey 是原已有凭据的管理资料与 owner 边界；注册/登录在当前原版基线被全局配置强制禁用。
// 公钥、计数器和认证器材料不会进入此管理模型或普通 HTTP 响应。
type Passkey struct {
	ID, UserID           string
	Name                 *string
	CreatedAt, UpdatedAt time.Time
	UsedAt               *time.Time
}
