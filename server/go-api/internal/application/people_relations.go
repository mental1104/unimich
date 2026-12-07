package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"strings"
)

// PeopleRelations 协调原聚类组邀请、人物迁移和共享；不读取或改写原片。
type PeopleRelations struct {
	store         ports.PeopleRelationsStore
	people        *People
	notifications ports.NotificationStore
	events        ports.ClusterNotifications
	jobs          ports.ClusterPeopleJobs
}

// NewPeopleRelations 装配 store/people 的资源权限及 notifications/events/jobs 副作用端口；生命周期归调用者。
func NewPeopleRelations(store ports.PeopleRelationsStore, people *People, notifications ports.NotificationStore, events ports.ClusterNotifications, jobs ports.ClusterPeopleJobs) *PeopleRelations {
	return &PeopleRelations{store, people, notifications, events, jobs}
}

// requireGroup 在 ctx 下检查 actor 的 group/permission；read 接受邀请，其他操作必须是成员，大小写与源集合一致。
func (s *PeopleRelations) requireGroup(ctx context.Context, actor domain.Actor, group, permission string) error {
	ok, e := s.store.ClusterAccess(ctx, actor.User.ID, group, permission == "clusterGroup.read")
	if e != nil {
		return e
	}
	if !ok || strings.ToLower(group) != group {
		return fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	return nil
}

// requireRequest 在 ctx 下检查 actor 对 id/permission 的资源权限；仅删除允许同组成员，管理员不绕过。
func (s *PeopleRelations) requireRequest(ctx context.Context, actor domain.Actor, id, permission string) error {
	ok, e := s.store.ClusterRequestAccess(ctx, actor.User.ID, id, permission == "clusterGroupRequest.delete")
	if e != nil {
		return e
	}
	if !ok || strings.ToLower(id) != id {
		return fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	return nil
}

// Requests 在 ctx 下读取 actor 收到的邀请；group 非 nil 时先检查组只读权限。
func (s *PeopleRelations) Requests(ctx context.Context, actor domain.Actor, group *string) ([]domain.ClusterRequest, error) {
	if group != nil {
		if e := s.requireGroup(ctx, actor, *group, "clusterGroup.read"); e != nil {
			return nil, e
		}
		return s.store.ClusterRequests(ctx, nil, group)
	}
	return s.store.ClusterRequests(ctx, &actor.User.ID, nil)
}

// Users 在 ctx 下返回 actor 可读 group 的有效公开成员，邀请未接受者也可查看。
func (s *PeopleRelations) Users(ctx context.Context, actor domain.Actor, group string) ([]domain.User, error) {
	if e := s.requireGroup(ctx, actor, group, "clusterGroup.read"); e != nil {
		return nil, e
	}
	return s.store.ClusterUsers(ctx, group, actor.User.ID)
}

// Invite 在 ctx 下由 actor 请求 group 邀请 user，新建时才持久化通知并推送，返回原记录及 inserted 标志。
func (s *PeopleRelations) Invite(ctx context.Context, actor domain.Actor, group, user string) (domain.ClusterRequest, bool, error) {
	if e := s.requireGroup(ctx, actor, group, "clusterGroupRequest.create"); e != nil {
		return domain.ClusterRequest{}, false, e
	}
	if user == actor.User.ID {
		return domain.ClusterRequest{}, false, fault(domain.Invalid, "Cannot request to join your own cluster group")
	}
	if _, e := s.store.ClusterUser(ctx, user); e != nil {
		if errors.Is(e, ports.ErrNotFound) {
			e = fault(domain.Invalid, "User not found")
		}
		return domain.ClusterRequest{}, false, e
	}
	r, inserted, e := s.store.UpsertClusterRequest(ctx, group, user)
	if e != nil || !inserted {
		return r, inserted, e
	}
	data, e := json.Marshal(struct {
		ClusterGroupID string `json:"clusterGroupId"`
	}{group})
	if e != nil {
		return r, true, e
	}
	// 源通知服务向 JSONB 列写 JSON.stringify 的字符串，公开 data 因而也是字符串，不能擅自改成对象。
	data, e = json.Marshal(string(data))
	if e != nil {
		return r, true, e
	}
	description := actor.User.Name + " asked you to join their cluster group"
	n, e := s.notifications.CreateNotification(ctx, domain.NotificationCreate{UserID: user, Level: "info", Type: "ClusterGroupRequest", Title: "Cluster Group Request", Description: &description, Data: data})
	if e != nil {
		return r, true, e
	}
	// 原邀请先提交，随后执行通知；失败不回滚邀请，也不因重复请求补发通知。
	e = s.events.UserNotification(ctx, user, n)
	return r, true, e
}

// Accept 在 ctx 下由 actor 接受 id，先原子迁移人物/面孔，再独立更新用户组并删除请求。
func (s *PeopleRelations) Accept(ctx context.Context, actor domain.Actor, id string) error {
	if e := s.requireRequest(ctx, actor, id, "clusterGroupRequest.read"); e != nil {
		return e
	}
	r, e := s.store.ClusterRequest(ctx, id)
	if errors.Is(e, ports.ErrNotFound) {
		return fault(domain.Invalid, "Request not found")
	}
	if e != nil {
		return e
	}
	if e = s.store.ReassignPeopleCluster(ctx, actor.User.ID, r.ClusterGroupID); e != nil {
		return e
	}
	if e = s.store.MoveUserCluster(ctx, actor.User.ID, r.ClusterGroupID); e != nil {
		return e
	}
	return s.store.DeleteClusterRequest(ctx, id)
}

// DeleteRequest 在 ctx 下授权 actor 撤销或拒绝 id；不影响同组其他请求。
func (s *PeopleRelations) DeleteRequest(ctx context.Context, actor domain.Actor, id string) error {
	if e := s.requireRequest(ctx, actor, id, "clusterGroupRequest.delete"); e != nil {
		return e
	}
	return s.store.DeleteClusterRequest(ctx, id)
}

// Regenerate 在 ctx 下检查 actor 是 group 成员，生产原全局去重强制识别任务。
func (s *PeopleRelations) Regenerate(ctx context.Context, actor domain.Actor, group string) error {
	if e := s.requireGroup(ctx, actor, group, "clusterGroup.admin"); e != nil {
		return e
	}
	return s.jobs.RegenerateClusterPeople(ctx, group)
}

// Leave 在 ctx 下将 actor 迁出 group；最后一位有效成员不能离开，人物拆分不搬动其他用户面孔。
func (s *PeopleRelations) Leave(ctx context.Context, actor domain.Actor, group string) error {
	if e := s.requireGroup(ctx, actor, group, "clusterGroup.leave"); e != nil {
		return e
	}
	other, e := s.store.ClusterOtherMembers(ctx, group, actor.User.ID)
	if e != nil {
		return e
	}
	if !other {
		return fault(domain.Invalid, "Cannot leave a cluster group without any other members")
	}
	newGroup, e := s.store.NewClusterGroup(ctx)
	if e != nil {
		return e
	}
	if e = s.store.ReassignPeopleCluster(ctx, actor.User.ID, newGroup); e != nil {
		return e
	}
	return s.store.MoveUserCluster(ctx, actor.User.ID, newGroup)
}

// Shares 在 ctx 下返回 actor 发送/收到且满足 query 的关系，不提升为管理员全局检索。
func (s *PeopleRelations) Shares(ctx context.Context, actor domain.Actor, query domain.PersonShareQuery) ([]domain.PersonShare, error) {
	return s.store.PersonShares(ctx, actor.User.ID, query)
}

// Share 在 ctx 下检查 actor 对 input 全部人物的权限及同组接收者，再单语句写入原授权表。
func (s *PeopleRelations) Share(ctx context.Context, actor domain.Actor, input domain.PersonShareUpsert) error {
	for _, id := range input.UserIDs {
		if id == actor.User.ID {
			return fault(domain.Invalid, "Cannot share a person with yourself")
		}
	}
	for _, id := range input.PersonIDs {
		if e := s.people.require(ctx, actor, actor.User.ID, id, "person.update"); e != nil {
			return e
		}
	}
	user, e := s.store.ClusterUser(ctx, actor.User.ID)
	if errors.Is(e, ports.ErrNotFound) {
		return fault(domain.Invalid, "User not found")
	}
	if e != nil {
		return e
	}
	users, e := s.store.ClusterUsers(ctx, user.ClusterGroupID, user.ID)
	if e != nil {
		return e
	}
	allowed := make(map[string]bool, len(users))
	for _, u := range users {
		allowed[u.ID] = true
	}
	for _, id := range input.UserIDs {
		if !allowed[id] {
			return fault(domain.Invalid, "All users must be in the same cluster group")
		}
	}
	return s.store.UpsertPersonShares(ctx, actor.User.ID, input)
}

// Unshare 在 ctx 下先检查 actor 对 items 所有指定 owner 的 update 权限，再仅删除本人发出的关系；接收版本仍保留。
func (s *PeopleRelations) Unshare(ctx context.Context, actor domain.Actor, items []domain.PersonShareDelete) error {
	for _, item := range items {
		owner := actor.User.ID
		if item.SharedByID != nil {
			owner = *item.SharedByID
		}
		if e := s.people.require(ctx, actor, owner, item.PersonID, "person.update"); e != nil {
			return e
		}
	}
	return s.store.DeletePersonShares(ctx, actor.User.ID, items)
}
