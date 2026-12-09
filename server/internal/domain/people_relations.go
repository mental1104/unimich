package domain

import "time"

// ClusterRequest 是原聚类组邀请，不携带发送者凭据或用户管理字段。
type ClusterRequest struct {
	ID, ClusterGroupID, UserID string
	CreatedAt                  time.Time
}

// PersonShare 是方向明确的人物授权；嵌套用户仅包含公开资料。
type PersonShare struct {
	PersonID     string           `json:"personId"`
	SharedByID   string           `json:"sharedById"`
	SharedWithID string           `json:"sharedWithId"`
	Role         string           `json:"role"`
	SharedBy     PersonSharedUser `json:"sharedBy"`
	SharedWith   PersonSharedUser `json:"sharedWith"`
}

// PersonShareQuery 保留原可选过滤；Direction 空串表示本人发送或收到的授权。
type PersonShareQuery struct {
	PersonID, SharedByID, SharedWithID, Role *string
	Direction                                string
}

// PersonShareUpsert 的 PersonIDs=nil 表示 everyone，显式空列表表示不修改任何人物。
type PersonShareUpsert struct {
	PersonIDs []string
	UserIDs   []string
	Role      string
}

// PersonShareDelete 的 SharedByID 只影响原授权检查，实际删除始终以当前发送者为边界。
type PersonShareDelete struct {
	PersonID     string  `json:"personId"`
	SharedWithID string  `json:"sharedWithId"`
	SharedByID   *string `json:"sharedById"`
}
