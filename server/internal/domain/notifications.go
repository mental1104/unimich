package domain

import (
	"encoding/json"
	"time"
)

// Notification 是通知持久化值，任意 JSON 对象数据只在协议/存储边界保留，不参与权限判断。
type Notification struct {
	ID, Level, Type, Title string
	CreatedAt              time.Time
	Description            *string
	Data                   json.RawMessage
	ReadAt                 *time.Time
}

// NotificationQuery 保存原可选筛选，Unread=false 不限制已读状态。
type NotificationQuery struct {
	ID, Level, Type *string
	Unread          bool
}

// NotificationCreate 是已验证的管理员发送输入；原服务忽略创建 readAt，故此处不承接该字段。
type NotificationCreate struct {
	UserID, Level, Type, Title string
	Description                *string
	Data                       json.RawMessage
}

// NotificationPatch 区分缺失 readAt 和显式 null；缺失字段仍沿用原空 SQL 更新失败。
type NotificationPatch struct {
	SetRead bool
	ReadAt  *time.Time
}
