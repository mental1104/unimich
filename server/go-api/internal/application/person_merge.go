package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"strings"
)

// Merge 依 ids 顺序为 actor 合并人物；首个可访问 ID 才是目标，跨 owner 冲突跳过且逐项失败不回滚其他成功项。
func (s *People) Merge(ctx context.Context, actor domain.Actor, ids []string) ([]domain.BulkIDResult, error) {
	if len(ids) < 2 {
		return nil, fault(domain.Invalid, "At least two people are required for merging")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return nil, fault(domain.Invalid, "Cannot merge a person into themselves")
		}
		seen[id] = true
	}
	results := make([]domain.BulkIDResult, len(ids))
	indices := map[string]int{}
	ordered := []string{}
	for i, id := range ids {
		results[i] = domain.BulkIDResult{ID: id, Error: "no_permission"}
		indices[id] = i
		allowed, e := s.store.PersonAccess(ctx, actor.User.ID, actor.User.ID, id, []string{"admin"})
		if e != nil {
			return nil, e
		}
		if allowed && strings.ToLower(id) == id {
			ordered = append(ordered, id)
			results[i].Error = "not_found"
		}
	}
	if len(ordered) == 0 {
		return results, nil
	}
	targetID := ordered[0]
	people, e := s.store.MergePeopleVersions(ctx, ordered)
	if e != nil {
		return nil, e
	}
	// 用结构化 tuple 避免 owner/group 拼接歧义；owner 顺序保留数据库首次出现顺序。
	type personKey struct{ owner, group string }
	lookup := map[personKey]domain.Person{}
	targets := map[string]domain.Person{}
	owners := []string{actor.User.ID}
	ownerSet := map[string]bool{actor.User.ID: true}
	for _, person := range people {
		lookup[personKey{person.OwnerID, person.ID}] = person
		if !ownerSet[person.OwnerID] {
			owners = append(owners, person.OwnerID)
			ownerSet[person.OwnerID] = true
		}
		if person.ID == targetID {
			targets[person.OwnerID] = person
		}
	}
	if _, ok := targets[actor.User.ID]; ok {
		results[indices[targetID]] = domain.BulkIDResult{ID: targetID, Success: true}
	}
	for _, sourceID := range ordered[1:] {
		for _, owner := range owners {
			source, ok := lookup[personKey{owner, sourceID}]
			if !ok {
				continue
			}
			target, exists := targets[owner]
			own := owner == actor.User.ID
			if !own && exists && ((target.Name != "" && source.Name != "") || (target.BirthDate != nil && source.BirthDate != nil)) {
				continue
			}
			// 每个 owner 独立执行，保持源 try/catch 部分写入边界；跨 owner 操作仅来自已授权组的真实版本。
			err := func() error {
				if !exists {
					moved, e := s.store.MovePersonGroup(ctx, owner, sourceID, targetID)
					if e == nil {
						targets[owner] = moved
					}
					return e
				}
				patch := domain.PersonPatch{}
				if target.Name == "" && source.Name != "" {
					patch.Name = &source.Name
				}
				if target.BirthDate == nil && source.BirthDate != nil {
					patch.SetBirthDate = true
					patch.BirthDate = source.BirthDate
				}
				if patch.Name != nil || patch.SetBirthDate {
					updated, e := s.store.UpdatePerson(ctx, owner, targetID, patch, nil)
					if e != nil {
						return e
					}
					targets[owner] = updated
				}
				if e := s.store.ReassignPersonFaces(ctx, owner, sourceID, targetID); e != nil {
					return e
				}
				paths, e := s.store.DeletePersonVersions(ctx, owner, []string{sourceID})
				if e != nil {
					return e
				}
				for _, path := range paths {
					if e = s.thumbnails.RemovePersonThumbnail(ctx, owner, sourceID, path); e != nil {
						return e
					}
				}
				if own {
					results[indices[sourceID]] = domain.BulkIDResult{ID: sourceID, Success: true}
				}
				return nil
			}()
			if err != nil && own {
				results[indices[sourceID]] = domain.BulkIDResult{ID: sourceID, Error: "unknown"}
			}
		}
	}
	// 延续已记录的安全差异：只清理本次授权组，避免源全局空组 sweep 影响无关用户。
	if e := s.store.DeleteEmptyPersonGroups(ctx, ordered); e != nil {
		return nil, e
	}
	return results, nil
}
