package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// PeopleRelationsStore 对接原聚类组及人物共享表，不执行迁移或原片操作；ctx 取消传播给数据库。
type PeopleRelationsStore interface {
	// ClusterAccess 检查 viewer 是否属于 groupID；invited 允许待处理邀请的接收者只读。
	ClusterAccess(ctx context.Context, viewer, groupID string, invited bool) (bool, error)
	// ClusterRequestAccess 检查 viewer 是否为邀请 id 的接收者；member 额外允许组成员撤销。
	ClusterRequestAccess(ctx context.Context, viewer, id string, member bool) (bool, error)
	// ClusterRequests 返回 user/group 指定的邀请，nil 不限制该字段，按创建时间升序。
	ClusterRequests(ctx context.Context, user, group *string) ([]domain.ClusterRequest, error)
	// ClusterRequest 加载 id，不存在返回 ErrNotFound。
	ClusterRequest(ctx context.Context, id string) (domain.ClusterRequest, error)
	// UpsertClusterRequest 写入 group/user 并返回真实记录及是否新建，不重复发通知。
	UpsertClusterRequest(ctx context.Context, group, user string) (domain.ClusterRequest, bool, error)
	// DeleteClusterRequest 删除已授权 id；调用者负责权限。
	DeleteClusterRequest(ctx context.Context, id string) error
	// ClusterUsers 返回 group 的有效用户，viewer 优先，其余按名称排序。
	ClusterUsers(ctx context.Context, group, viewer string) ([]domain.User, error)
	// ClusterUser 加载未删除 user；缺失返回 ErrNotFound。
	ClusterUser(ctx context.Context, user string) (domain.User, error)
	// ClusterOtherMembers 查询 group 中除 user 外是否还有未删除成员。
	ClusterOtherMembers(ctx context.Context, group, user string) (bool, error)
	// NewClusterGroup 创建原默认字段的空聚类组并返回 ID。
	NewClusterGroup(ctx context.Context) (string, error)
	// ReassignPeopleCluster 在一个事务内迁移 user 的人物及本人资产面孔，保留其他 owner；用户组字段另行更新。
	ReassignPeopleCluster(ctx context.Context, user, newGroup string) error
	// MoveUserCluster 更新 user 的聚类组字段，与人物迁移保持原独立提交边界。
	MoveUserCluster(ctx context.Context, user, group string) error
	// PersonShares 查询 viewer 的方向授权和 query 过滤，不可读取无关授权。
	PersonShares(ctx context.Context, viewer string, query domain.PersonShareQuery) ([]domain.PersonShare, error)
	// UpsertPersonShares 为 owner 写 input 授权，由原触发器生成接收版本。
	UpsertPersonShares(ctx context.Context, owner string, input domain.PersonShareUpsert) error
	// DeletePersonShares 删除 owner 发出的 items 授权，不删除接收者人物版本。
	DeletePersonShares(ctx context.Context, owner string, items []domain.PersonShareDelete) error
}

// ClusterPeopleJobs 只生产原聚类重建作业，不执行识别或伪造作业终态。
type ClusterPeopleJobs interface {
	// RegenerateClusterPeople 为 group 生产强制重建任务，沿用原全局作业名去重。
	RegenerateClusterPeople(ctx context.Context, group string) error
}

// ClusterNotifications 发送已持久化的新邀请通知，用户房间之外不可收到。
type ClusterNotifications interface {
	// UserNotification 向 user 的原 Socket.IO 房间发布 notification；不携带内部 owner 字段。
	UserNotification(ctx context.Context, user string, notification domain.Notification) error
}
