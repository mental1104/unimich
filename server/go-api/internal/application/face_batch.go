package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FaceAssignment 保存原重分配项；OwnerID 空值采用当前查看者，只用于人物权限检查。
type FaceAssignment struct{ PersonID, AssetID, OwnerID string }

// ReassignBatch 在 ctx 下先验证全部人物写权限，再按输入顺序移动实际有 person.create 资源权限的面孔。
// 结果每个输入保留一份原目标人物快照，空匹配仍返回该项；特征图在所有移动后按首次登记顺序生成，不重载响应快照。
func (s *Faces) ReassignBatch(ctx context.Context, actor domain.Actor, targetID string, items []FaceAssignment) ([]domain.Person, error) {
	if e := s.people.require(ctx, actor, actor.User.ID, targetID, "person.update"); e != nil {
		return nil, e
	}
	for _, item := range items {
		owner := item.OwnerID
		if owner == "" {
			owner = actor.User.ID
		}
		if e := s.people.require(ctx, actor, owner, item.PersonID, "person.update"); e != nil {
			return nil, e
		}
	}
	target, e := s.people.store.Person(ctx, actor.User.ID, targetID)
	if e != nil {
		return nil, e
	}
	out := make([]domain.Person, 0, len(items))
	changed := []domain.Person{}
	seen := map[string]bool{}
	// addFeature 保留原 Map 的首次插入顺序与 owner/group 组合去重，后续同组重复项不得重复投递。
	addFeature := func(p domain.Person) {
		key := p.OwnerID + ":" + p.ID
		if !seen[key] {
			seen[key] = true
			changed = append(changed, p)
		}
	}
	for _, item := range items {
		faces, e := s.store.FacesForPersonAsset(ctx, actor.User.ID, item.AssetID, item.PersonID)
		if e != nil {
			return nil, e
		}
		for _, face := range faces {
			allowed, e := s.store.FaceOwner(ctx, actor.User.ID, face.ID)
			if e != nil {
				return nil, e
			}
			if !allowed {
				continue
			}
			if target.FaceID == nil {
				addFeature(target)
			}
			if face.Person != nil && face.Person.FaceID != nil && *face.Person.FaceID == face.ID {
				addFeature(*face.Person)
			}
			if e = s.store.ReassignFace(ctx, face.ID, targetID); e != nil {
				return nil, e
			}
		}
		out = append(out, target)
	}
	for _, p := range changed {
		if e = s.newFeature(ctx, p); e != nil {
			return nil, e
		}
	}
	return out, nil
}
