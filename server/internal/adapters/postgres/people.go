package postgres

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"strings"
)

// PersonAccess 在 ctx 下计算 viewer 对 owner/group 的原方向权限；不存在不等于全局管理员可见。
func (s *MediaStore) PersonAccess(ctx context.Context, viewerID, ownerID, groupID string, roles []string) (bool, error) {
	allowed, e := s.q.PersonAccess(ctx, sqlcgen.PersonAccessParams{ViewerID: viewerID, OwnerID: ownerID, GroupID: groupID, Roles: roles})
	return allowed != nil && *allowed, e
}

// decodePerson 把 PostgreSQL JSON 投影转换为人物领域数据，raw 不包含用户凭据。
func decodePerson(raw []byte) (domain.Person, error) {
	var p domain.Person
	e := json.Unmarshal(raw, &p)
	return p, e
}

// Person 在 ctx 下加载 owner/group 的本地版本和共享资料，数据库缺失映射为 ErrNotFound。
func (s *MediaStore) Person(ctx context.Context, ownerID, groupID string) (domain.Person, error) {
	raw, e := s.q.ReadPersonVersion(ctx, sqlcgen.ReadPersonVersionParams{OwnerId: ownerID, PersonGroupId: groupID})
	if e != nil {
		return domain.Person{}, databaseError(e)
	}
	return decodePerson(raw)
}

// CreatePerson 在 ctx 下依原顺序建立 group 与 owner 版本，不伪造面孔或缩略图。
func (s *MediaStore) CreatePerson(ctx context.Context, ownerID string, patch domain.PersonPatch) (domain.Person, error) {
	id, e := s.q.CreatePersonGroup(ctx, ownerID)
	if e != nil {
		return domain.Person{}, e
	}
	e = s.q.CreatePersonVersion(ctx, sqlcgen.CreatePersonVersionParams{OwnerID: ownerID, GroupID: id, Name: patch.Name, BirthDate: patch.BirthDate, Hidden: patch.Hidden, Favorite: patch.Favorite, Color: patch.Color})
	if e != nil {
		return domain.Person{}, e
	}
	return s.Person(ctx, ownerID, id)
}

// UpdatePerson 在 ctx 下更新 owner/group 的显式字段，随后读取原触发器生成的更新时间和共享资料。
func (s *MediaStore) UpdatePerson(ctx context.Context, ownerID, groupID string, patch domain.PersonPatch, faceID *string) (domain.Person, error) {
	n, e := s.q.UpdatePersonVersion(ctx, sqlcgen.UpdatePersonVersionParams{OwnerID: ownerID, GroupID: groupID, Name: patch.Name, BirthDate: patch.BirthDate, SetBirthDate: patch.SetBirthDate, Hidden: patch.Hidden, Favorite: patch.Favorite, Color: patch.Color, SetColor: patch.SetColor, FaceID: faceID})
	if e != nil {
		return domain.Person{}, e
	}
	if n == 0 {
		return domain.Person{}, ports.ErrNotFound
	}
	return s.Person(ctx, ownerID, groupID)
}

// UpdateSharedPersonNames 在 ctx 下传播 viewer 对 group 有权修改的共享名称与生日；个人字段不传播。
func (s *MediaStore) UpdateSharedPersonNames(ctx context.Context, viewerID, groupID string, patch domain.PersonPatch) error {
	return s.q.UpdateWritablePersonNames(ctx, sqlcgen.UpdateWritablePersonNamesParams{ViewerID: viewerID, GroupID: groupID, Name: patch.Name, BirthDate: patch.BirthDate, SetBirthDate: patch.SetBirthDate})
}

// PersonFeatureFace 在 ctx 下查 group/asset 的有效面孔，保留原不额外筛选 isVisible 的规则。
func (s *MediaStore) PersonFeatureFace(ctx context.Context, groupID, assetID string) (string, error) {
	id, e := s.q.PersonFeatureFace(ctx, sqlcgen.PersonFeatureFaceParams{PersonGroupId: &groupID, AssetId: assetID})
	return id, databaseError(e)
}

// People 在 ctx 的同一只读快照内完成 query 分页和批量投影，避免 N+1 请求及分页计数漂移。
func (s *MediaStore) People(ctx context.Context, viewerID string, query domain.PeopleQuery) (domain.PeoplePage, error) {
	result := domain.PeoplePage{People: []domain.Person{}}
	tx, e := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if e != nil {
		return result, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	// 仅 Web 人物目录请求使用账号顺序。在同一只读快照里先排列授权 ID，再取本页详情。
	take, skip := query.Size+1, (query.Page-1)*int64(query.Size)
	var saved string
	var headings map[string]string
	if query.WebOrder {
		if e := tx.QueryRow(ctx, `SELECT coalesce((SELECT value->>'order' FROM user_metadata WHERE "userId"=$1 AND key='fork-browse:people'),'')`, viewerID).Scan(&saved); e != nil {
			return result, e
		}
		if query.Grouped {
			if e := tx.QueryRow(ctx, `SELECT coalesce((SELECT value FROM user_metadata WHERE "userId"=$1 AND key='fork-browse:people-headings'),'{}'::jsonb)`, viewerID).Scan(&headings); e != nil {
				return result, e
			}
		}
		if saved != "" || len(headings) > 0 {
			take, skip = 2147483647, 0
		}
	}
	page, e := q.ListPersonIDs(ctx, sqlcgen.ListPersonIDsParams{Ignored: query.Ignored, Recent: query.Recent, Ratings: query.Ratings, ViewerID: viewerID, Hidden: query.Hidden, Favorite: query.Favorite, Name: query.Name, SharedBy: query.SharedByID, SharedWith: query.SharedWithID, WithHidden: query.WithHidden, ClosestPerson: query.ClosestPersonID, ClosestFace: query.ClosestFaceID, Take: take, Skip: skip})
	if e != nil {
		return result, e
	}
	if saved != "" || len(headings) > 0 {
		page.Ids = orderedPersonPage(page.Ids, saved, headings, query.Page, query.Size)
	}
	result.Total = page.Total
	result.Hidden = page.HiddenCount
	result.HasNextPage = len(page.Ids) > int(query.Size)
	if result.HasNextPage {
		page.Ids = page.Ids[:query.Size]
	}
	if len(page.Ids) > 0 {
		rows, e := q.ReadPersonVersions(ctx, sqlcgen.ReadPersonVersionsParams{OwnerId: viewerID, Column2: page.Ids})
		if e != nil {
			return result, e
		}
		byID := make(map[string]domain.Person, len(rows))
		for _, raw := range rows {
			p, e := decodePerson(raw)
			if e != nil {
				return result, e
			}
			byID[p.ID] = p
		}
		for _, id := range page.Ids {
			result.People = append(result.People, byID[id])
		}
	}
	return result, tx.Commit(ctx)
}

// PersonStatistics 在 ctx 下统计 viewer 对 group 可见的实际去重资产数。
func (s *MediaStore) PersonStatistics(ctx context.Context, viewerID, groupID string) (int64, error) {
	return s.q.PersonStatistics(ctx, sqlcgen.PersonStatisticsParams{ViewerID: viewerID, GroupID: groupID})
}

// PersonThumbnail 在 ctx 下优先本人缩略图，其次选用授予 viewer 的共享图，缺组映射 ErrNotFound。
func (s *MediaStore) PersonThumbnail(ctx context.Context, viewerID, groupID string) (string, error) {
	path, e := s.q.PersonThumbnail(ctx, sqlcgen.PersonThumbnailParams{OwnerId: viewerID, ID: groupID})
	return path, databaseError(e)
}

// DeletePersonVersions 在 ctx 下删除 owner 的 groups，按数据库实际删除结果返回派生图路径。
func (s *MediaStore) DeletePersonVersions(ctx context.Context, ownerID string, groups []string) ([]string, error) {
	rows, e := s.q.DeletePersonVersions(ctx, sqlcgen.DeletePersonVersionsParams{OwnerId: ownerID, Column2: groups})
	paths := make([]string, 0, len(rows))
	for _, r := range rows {
		paths = append(paths, r.ThumbnailPath)
	}
	return paths, e
}

// DeleteEmptyPersonGroups 在 ctx 下仅清理 groups 内已无人物版本的组；不对无关账号执行全局 sweep。
func (s *MediaStore) DeleteEmptyPersonGroups(ctx context.Context, groups []string) error {
	return s.q.DeleteEmptyPersonGroups(ctx, groups)
}

func orderedPersonPage(ids []string, saved string, headings map[string]string, page int64, size int32) []string {
	if size <= 0 || page < 1 || page-1 > int64(len(ids))/int64(size) {
		return nil
	}
	allowed := make(map[string]bool, len(ids))
	for _, id := range ids {
		allowed[id] = true
	}
	ordered := make([]string, 0, len(ids))
	for _, id := range strings.Split(saved, ",") {
		if allowed[id] {
			ordered = append(ordered, id)
			delete(allowed, id)
		}
	}
	for _, id := range ids {
		if allowed[id] {
			ordered = append(ordered, id)
		}
	}
	// 只对已授权并符合筛选的 ID 分组，先拼接完整分组再分页，避免小标题被未分组人物挤到后页。
	if len(headings) > 0 {
		groups := make(map[string][]string)
		var titles []string
		for _, id := range ordered {
			title := headings[id]
			if title != "" && len(groups[title]) == 0 {
				titles = append(titles, title)
			}
			groups[title] = append(groups[title], id)
		}
		ordered = ordered[:0]
		// 只移动有可见成员的分组。未排序的新标题接在后面，未分组仍然最后。
		var preferred []string
		if raw := headings["headingOrder"]; raw != "" && json.Unmarshal([]byte(raw), &preferred) == nil {
			for _, title := range preferred {
				if title != "" {
					ordered = append(ordered, groups[title]...)
					delete(groups, title)
				}
			}
		}
		for _, title := range titles {
			ordered = append(ordered, groups[title]...)
		}
		ordered = append(ordered, groups[""]...)
	}
	start := int((page - 1) * int64(size))
	return ordered[start:min(len(ordered), start+int(size)+1)]
}
