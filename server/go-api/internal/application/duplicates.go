package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"math"
	"strings"
	"time"
)

// Duplicates 读取、解除与处置真实分组；旁车和永久删除继续交原 worker。
type Duplicates struct {
	store   ports.DuplicateStore
	sidecar ports.SidecarJobs
	jobs    ports.AssetDeletionJobs
	config  *ServerInfo
	events  ports.DuplicateEvents
}

// NewDuplicates 绑定 store、sidecar/jobs、config 和 events，不替代原 worker 的重复检测任务。
func NewDuplicates(store ports.DuplicateStore, sidecar ports.SidecarJobs, jobs ports.AssetDeletionJobs, config *ServerInfo, events ports.DuplicateEvents) *Duplicates {
	return &Duplicates{store: store, sidecar: sidecar, jobs: jobs, config: config, events: events}
}

// List 在 ctx 下读取 actor 的分组；单成员清理严格限定 actor，避免原跨用户更新。
func (s *Duplicates) List(ctx context.Context, actor domain.Actor) ([]domain.DuplicateGroup, error) {
	return s.store.DuplicateGroups(ctx, actor.User.ID)
}

// Resolve 在 ctx 下先校验 actor 的全部组权限，再按 groups 顺序逐组处理；单组内部失败保留 unknown 并继续。
func (s *Duplicates) Resolve(ctx context.Context, actor domain.Actor, groups []domain.DuplicateResolution) ([]domain.DuplicateResolutionResult, error) {
	ids := make([]string, 0, len(groups))
	for _, g := range groups {
		ids = append(ids, g.ID)
	}
	owned, e := s.store.OwnedDuplicateIDs(ctx, actor.User.ID, ids)
	if e != nil {
		return nil, e
	}
	allowed := stringSet(owned)
	for _, id := range ids {
		if actor.SharedLink != nil || !allowed[id] {
			return nil, fault(domain.Invalid, "Not found or no duplicate.delete access")
		}
	}
	result := make([]domain.DuplicateResolutionResult, 0, len(groups))
	for _, g := range groups {
		row, e := s.resolveGroup(ctx, actor, g)
		if e != nil {
			row = domain.DuplicateResolutionResult{ID: g.ID, Error: "unknown"}
		}
		result = append(result, row)
	}
	return result, nil
}

// resolveGroup 在 ctx 下处置 actor 的 input；忽略组外资产，验证完整且互斥分区后才写入。
func (s *Duplicates) resolveGroup(ctx context.Context, actor domain.Actor, input domain.DuplicateResolution) (domain.DuplicateResolutionResult, error) {
	result := domain.DuplicateResolutionResult{ID: input.ID}
	group, e := s.store.DuplicateGroup(ctx, actor.User.ID, input.ID)
	if e != nil {
		return result, e
	}
	if len(group.Members) == 0 {
		result.Error = "not_found"
		return result, nil
	}
	members := make([]string, 0, len(group.Members))
	for _, m := range group.Members {
		members = append(members, m.Asset.ID)
	}
	present := stringSet(members)
	keep, trash := []string{}, []string{}
	for _, id := range input.Keep {
		if present[id] {
			keep = append(keep, id)
		}
	}
	for _, id := range input.Trash {
		if present[id] {
			trash = append(trash, id)
		}
	}
	k, t := stringSet(keep), stringSet(trash)
	for _, id := range members {
		if k[id] && t[id] {
			result.Error = "validation"
			result.Message = "An asset cannot be in both keepAssetIds and trashAssetIds"
			return result, nil
		}
		if !k[id] && !t[id] {
			result.Error = "validation"
			result.Message = "Every asset must be in either keepAssetIds or trashAssetIds"
			return result, nil
		}
	}
	if len(trash) > 0 {
		elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
		allowed, e := s.store.MutableAssetIDs(ctx, actor.User.ID, trash, elevated)
		if e != nil {
			return result, e
		}
		if len(stringSet(allowed)) != len(trash) {
			result.Error = "no_permission"
			result.Message = "No permission to delete assets"
			return result, nil
		}
	}
	patch := domain.AssetFieldsPatch{SetDuplicate: true}
	if len(keep) == 1 && len(trash) > 0 {
		fields, exif, tags, values := duplicateMerge(group.Members)
		patch.Favorite = fields.Favorite
		patch.Visibility = fields.Visibility
		if e = s.store.MergeDuplicateAlbums(ctx, actor.User.ID, keep[0], members); e != nil {
			return result, e
		}
		if len(tags) > 0 {
			if e = s.store.ReplaceDuplicateTags(ctx, actor.User.ID, keep[0], tags, values); e != nil {
				return result, e
			}
		}
		hasExif := len(editDuplicateProperties(exif)) > 0
		if hasExif {
			if e = s.store.PatchEXIF(ctx, actor.User.ID, keep, exif, false); e != nil {
				return result, e
			}
		}
		if hasExif || len(tags) > 0 {
			if _, e = s.sidecar.WriteSidecar(ctx, keep[0]); e != nil {
				return result, e
			}
		}
	}
	if len(keep) > 0 {
		if _, e = s.store.PatchAssetFields(ctx, actor.User.ID, keep, patch); e != nil {
			return result, e
		}
	}
	if len(trash) > 0 {
		config, e := s.config.Configuration(ctx, "all", false)
		if e != nil {
			return result, e
		}
		enabled, _ := configValue(config, "trash", "enabled").(bool)
		force := !enabled
		if e = s.store.TrashDuplicateAssets(ctx, actor.User.ID, trash, force); e != nil {
			return result, e
		}
		if force {
			if _, e = s.jobs.EmptyAssetTrash(ctx); e != nil {
				return result, e
			}
		} else if e = s.events.AssetsTrashed(ctx, actor.User.ID, trash); e != nil {
			return result, e
		}
	}
	result.Success = true
	return result, nil
}

// editDuplicateProperties 返回 merge 会写入的属性，仅用于判定是否需要原旁车任务。
func editDuplicateProperties(p domain.EXIFPatch) []string {
	r := []string{}
	if p.Description != nil {
		r = append(r, "description")
	}
	if p.RatingSet {
		r = append(r, "rating")
	}
	if p.Latitude != nil {
		r = append(r, "latitude")
	}
	if p.Longitude != nil {
		r = append(r, "longitude")
	}
	return r
}

// duplicateMerge 按 members 原日期顺序合并收藏、可见性、正评分、唯一描述行/坐标和标签；不写数据库。
func duplicateMerge(members []domain.DuplicateMember) (domain.AssetFieldsPatch, domain.EXIFPatch, []string, []string) {
	favorite := false
	visibility := "timeline"
	exif := domain.EXIFPatch{}
	var rating int32
	lines, tags, values := []string{}, []string{}, []string{}
	lineSet, tagSet, valueSet := map[string]bool{}, map[string]bool{}, map[string]bool{}
	lat, lon := map[float64]bool{}, map[float64]bool{}
	for _, m := range members {
		a := m.Asset
		favorite = favorite || a.Favorite
		if a.Visibility == "archive" {
			visibility = "archive"
		}
		if a.EXIF != nil {
			x := a.EXIF
			if x.Rating != nil && *x.Rating > rating {
				rating = *x.Rating
			}
			for _, line := range strings.Split(x.Description, "\n") {
				line = strings.Trim(line, "\u0009\u000a\u000b\u000c\u000d \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
				if line != "" && !lineSet[line] {
					lineSet[line] = true
					lines = append(lines, line)
				}
			}
			if x.Latitude != nil && !math.IsNaN(*x.Latitude) && !math.IsInf(*x.Latitude, 0) {
				lat[*x.Latitude] = true
			}
			if x.Longitude != nil && !math.IsNaN(*x.Longitude) && !math.IsInf(*x.Longitude, 0) {
				lon[*x.Longitude] = true
			}
		}
		for _, t := range m.Tags {
			if t.Tag.ID != "" && !tagSet[t.Tag.ID] {
				tagSet[t.Tag.ID] = true
				tags = append(tags, t.Tag.ID)
			}
			if t.Tag.Value != "" && !valueSet[t.Tag.Value] {
				valueSet[t.Tag.Value] = true
				values = append(values, t.Tag.Value)
			}
		}
	}
	if rating > 0 {
		exif.RatingSet = true
		exif.Rating = &rating
	}
	if len(lines) > 0 {
		description := strings.Join(lines, "\n")
		exif.Description = &description
	}
	if len(lat) == 1 && len(lon) == 1 {
		for v := range lat {
			v := v
			exif.Latitude = &v
		}
		for v := range lon {
			v := v
			exif.Longitude = &v
		}
	}
	return domain.AssetFieldsPatch{Favorite: &favorite, Visibility: &visibility}, exif, tags, values
}

// Dismiss 在 ctx 下先验证 actor 对全部 ids 的所有权，再解除关联；混合批次不部分写入。
func (s *Duplicates) Dismiss(ctx context.Context, actor domain.Actor, ids []string) error {
	owned, e := s.store.OwnedDuplicateIDs(ctx, actor.User.ID, ids)
	if e != nil {
		return e
	}
	lookup := stringSet(owned)
	for _, id := range ids {
		if actor.SharedLink != nil || !lookup[id] {
			return fault(domain.Invalid, "Not found or no duplicate.delete access")
		}
	}
	return s.store.DismissDuplicateGroups(ctx, actor.User.ID, ids)
}
