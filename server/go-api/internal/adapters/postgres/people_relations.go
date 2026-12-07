package postgres

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// ClusterAccess 在 ctx 下计算 viewer 对 group 的成员或 invited 访问，不受管理员身份影响。
func (s *MediaStore) ClusterAccess(ctx context.Context, viewer, group string, invited bool) (bool, error) {
	v, e := s.q.ClusterAccess(ctx, sqlcgen.ClusterAccessParams{Viewer: viewer, GroupID: group, Invited: invited})
	return v != nil && *v, e
}

// ClusterRequestAccess 在 ctx 下检查 viewer 的 id 接收关系，member 允许同组成员撤销。
func (s *MediaStore) ClusterRequestAccess(ctx context.Context, viewer, id string, member bool) (bool, error) {
	return s.q.ClusterRequestAccess(ctx, sqlcgen.ClusterRequestAccessParams{Viewer: viewer, ID: id, Member: member})
}

// clusterRequestModel 将 row 转成无数据库内部字段的邀请。
func clusterRequestModel(row sqlcgen.ClusterGroupRequest) domain.ClusterRequest {
	return domain.ClusterRequest{ID: row.ID, ClusterGroupID: row.ClusterGroupId, UserID: row.UserId, CreatedAt: row.CreatedAt}
}

// ClusterRequests 在 ctx 下按 user/group 过滤；返回非 nil 列表。
func (s *MediaStore) ClusterRequests(ctx context.Context, user, group *string) ([]domain.ClusterRequest, error) {
	rows, e := s.q.ClusterRequests(ctx, sqlcgen.ClusterRequestsParams{UserID: user, GroupID: group})
	out := make([]domain.ClusterRequest, 0, len(rows))
	for _, r := range rows {
		out = append(out, clusterRequestModel(r))
	}
	return out, e
}

// ClusterRequest 在 ctx 下读取 id，数据库无行统一映射端口缺失。
func (s *MediaStore) ClusterRequest(ctx context.Context, id string) (domain.ClusterRequest, error) {
	r, e := s.q.ReadClusterRequest(ctx, id)
	return clusterRequestModel(r), databaseError(e)
}

// UpsertClusterRequest 在 ctx 下写 group/user，重复记录保留原 ID 与时间。
func (s *MediaStore) UpsertClusterRequest(ctx context.Context, group, user string) (domain.ClusterRequest, bool, error) {
	r, e := s.q.UpsertClusterRequest(ctx, sqlcgen.UpsertClusterRequestParams{ClusterGroupId: group, UserId: user})
	return domain.ClusterRequest{ID: r.ID, ClusterGroupID: r.ClusterGroupId, UserID: r.UserId, CreatedAt: r.CreatedAt}, r.Inserted, e
}

// DeleteClusterRequest 在 ctx 下删除已授权 id，不扩大到同组其他邀请。
func (s *MediaStore) DeleteClusterRequest(ctx context.Context, id string) error {
	return s.q.DeleteClusterRequest(ctx, id)
}

// ClusterUsers 在 ctx 下读取 group 成员并按 viewer 优先排序，转换值不向 HTTP 泄漏密码。
func (s *MediaStore) ClusterUsers(ctx context.Context, group, viewer string) ([]domain.User, error) {
	rows, e := s.q.ClusterUsers(ctx, sqlcgen.ClusterUsersParams{ClusterGroupId: group, ID: viewer})
	out := make([]domain.User, 0, len(rows))
	for _, r := range rows {
		out = append(out, userModel(r))
	}
	return out, e
}

// ClusterUser 在 ctx 下读取 user 的有效版本，缺失返回 ErrNotFound。
func (s *MediaStore) ClusterUser(ctx context.Context, user string) (domain.User, error) {
	r, e := s.q.ClusterUser(ctx, user)
	return userModel(r), databaseError(e)
}

// ClusterOtherMembers 在 ctx 下判断 group 中除 user 外的有效成员。
func (s *MediaStore) ClusterOtherMembers(ctx context.Context, group, user string) (bool, error) {
	return s.q.ClusterOtherMembers(ctx, sqlcgen.ClusterOtherMembersParams{ClusterGroupId: group, ID: user})
}

// NewClusterGroup 在 ctx 下创建原默认聚类组，不提前添加成员或授权。
func (s *MediaStore) NewClusterGroup(ctx context.Context) (string, error) {
	return s.q.NewClusterGroup(ctx)
}

// MoveUserCluster 在 ctx 下单独提交 user 的 group 字段，保持原服务的提交顺序。
func (s *MediaStore) MoveUserCluster(ctx context.Context, user, group string) error {
	return s.q.MoveUserCluster(ctx, sqlcgen.MoveUserClusterParams{ID: user, ClusterGroupId: group})
}

// ReassignPeopleCluster 在 ctx 的事务中迁移 user 的独有组及共享版本到 newGroup；任一步失败回滚全部人物/面孔修改。
func (s *MediaStore) ReassignPeopleCluster(ctx context.Context, user, newGroup string) error {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if e = q.MoveExclusivePersonGroups(ctx, sqlcgen.MoveExclusivePersonGroupsParams{Owner: user, NewCluster: newGroup}); e != nil {
		return e
	}
	rows, e := q.SplitSharedPersonGroups(ctx, sqlcgen.SplitSharedPersonGroupsParams{Owner: user, NewCluster: newGroup})
	if e != nil {
		return e
	}
	if len(rows) > 0 {
		oldIDs, newIDs := make([]string, 0, len(rows)), make([]string, 0, len(rows))
		for _, r := range rows {
			oldIDs = append(oldIDs, r.OldID)
			newIDs = append(newIDs, r.NewID)
		}
		if e = q.MovePersonVersions(ctx, sqlcgen.MovePersonVersionsParams{Owner: user, OldIds: oldIDs, NewIds: newIDs}); e != nil {
			return e
		}
		if e = q.MoveOwnedFaces(ctx, sqlcgen.MoveOwnedFacesParams{Owner: user, OldIds: oldIDs, NewIds: newIDs}); e != nil {
			return e
		}
	}
	return tx.Commit(ctx)
}

// PersonShares 在 ctx 下批量解码 viewer/query 的公开关系，不进行 N+1 用户查询。
func (s *MediaStore) PersonShares(ctx context.Context, viewer string, query domain.PersonShareQuery) ([]domain.PersonShare, error) {
	rows, e := s.q.PersonShares(ctx, sqlcgen.PersonSharesParams{Viewer: viewer, Direction: query.Direction, PersonID: query.PersonID, SharedBy: query.SharedByID, SharedWith: query.SharedWithID, Role: query.Role})
	if e != nil {
		return nil, e
	}
	out := make([]domain.PersonShare, 0, len(rows))
	for _, raw := range rows {
		var share domain.PersonShare
		if e = json.Unmarshal(raw, &share); e != nil {
			return nil, e
		}
		out = append(out, share)
	}
	return out, nil
}

// UpsertPersonShares 在 ctx 下以单语句写 owner/input，显式空列表不触发语句级触发器。
func (s *MediaStore) UpsertPersonShares(ctx context.Context, owner string, input domain.PersonShareUpsert) error {
	if len(input.UserIDs) == 0 || (input.PersonIDs != nil && len(input.PersonIDs) == 0) {
		return nil
	}
	if input.PersonIDs == nil {
		return s.q.ShareAllOwnedPeople(ctx, sqlcgen.ShareAllOwnedPeopleParams{Owner: owner, UserIds: input.UserIDs, Role: sqlcgen.PersonUserRoleEnum(input.Role)})
	}
	return s.q.UpsertPersonShares(ctx, sqlcgen.UpsertPersonSharesParams{Owner: owner, UserIds: input.UserIDs, PersonIds: input.PersonIDs, Role: sqlcgen.PersonUserRoleEnum(input.Role)})
}

// DeletePersonShares 在 ctx 下删除 owner 发出的精确 items 对，不删除接收版本或其他发送者。
func (s *MediaStore) DeletePersonShares(ctx context.Context, owner string, items []domain.PersonShareDelete) error {
	if len(items) == 0 {
		return nil
	}
	people, users := make([]string, 0, len(items)), make([]string, 0, len(items))
	for _, item := range items {
		people = append(people, item.PersonID)
		users = append(users, item.SharedWithID)
	}
	return s.q.DeletePersonShares(ctx, sqlcgen.DeletePersonSharesParams{Owner: owner, PersonIds: people, UserIds: users})
}
