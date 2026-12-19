package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"strings"
	"time"
)

// Tags 组合标签树、资源权限、EXIF 和原 sidecar worker；标签拥有者不获得他人资产修改权限。
type Tags struct {
	workflows ports.WorkflowEvents
	store     ports.TagStore
	mutable   ports.AssetUpdateStore
	jobs      ports.SidecarJobs
}

// NewTags 为 store/mutable/jobs/workflows 构造用例，不拥有连接生命周期；workflows 仅接收原成功新增关联事件。
func NewTags(store ports.TagStore, mutable ports.AssetUpdateStore, jobs ports.SidecarJobs, workflows ports.WorkflowEvents) *Tags {
	return &Tags{store: store, mutable: mutable, jobs: jobs, workflows: workflows}
}

// requireTag 在 ctx 下确认 actor 拥有 id，permission 仅用于原资源错误文案，不代替 HTTP scope 检查。
func (s *Tags) requireTag(ctx context.Context, actor domain.Actor, id, permission string) error {
	ids, e := s.store.OwnedTagIDs(ctx, actor.User.ID, []string{id})
	if e != nil {
		return e
	}
	// 原 requireAccess 对请求字符串与数据库返回 UUID 做精确集合比较，大写形式不能按行数放行。
	if !stringSet(ids)[id] {
		return fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	return nil
}

// List 在 ctx 下返回 actor 本人的完整标签树，包含空的父标签。
func (s *Tags) List(ctx context.Context, actor domain.Actor) ([]domain.Tag, error) {
	return s.store.Tags(ctx, actor.User.ID)
}

// Get 在 ctx 下加载 actor 拥有的 id；权限错误先于标签内容读取。
func (s *Tags) Get(ctx context.Context, actor domain.Actor, id string) (domain.Tag, error) {
	if e := s.requireTag(ctx, actor, id, "tag.read"); e != nil {
		return domain.Tag{}, e
	}
	return s.store.Tag(ctx, id)
}

// Create 在 ctx 下为 actor 创建 name、可选 parent/color；仅已有父标签允许形成完整路径，重复值返回原 400。
func (s *Tags) Create(ctx context.Context, actor domain.Actor, name string, parent, color *string) (domain.Tag, error) {
	value := name
	if parent != nil {
		if e := s.requireTag(ctx, actor, *parent, "tag.read"); e != nil {
			return domain.Tag{}, e
		}
		tag, e := s.store.Tag(ctx, *parent)
		if e != nil {
			return domain.Tag{}, e
		}
		value = tag.Value + "/" + name
	}
	_, e := s.store.TagValue(ctx, actor.User.ID, value)
	if e == nil {
		return domain.Tag{}, fault(domain.Invalid, "A tag with that name already exists")
	}
	if !errors.Is(e, ports.ErrNotFound) {
		return domain.Tag{}, e
	}
	return s.store.CreateTag(ctx, actor.User.ID, value, parent, color)
}

// Upsert 在 ctx 下按 values 的原字符串去重再逐级创建；空路径忽略，归一化为同一路径的不同字符串仍分别返回。
func (s *Tags) Upsert(ctx context.Context, actor domain.Actor, values []string) ([]domain.Tag, error) {
	seen := map[string]bool{}
	result := []domain.Tag{}
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		var parent *string
		var tag domain.Tag
		for _, part := range strings.Split(value, "/") {
			if part == "" {
				continue
			}
			full := part
			if parent != nil {
				full = tag.Value + "/" + part
			}
			var e error
			tag, e = s.store.UpsertTag(ctx, actor.User.ID, full, parent)
			if e != nil {
				return nil, e
			}
			id := tag.ID
			parent = &id
		}
		if parent != nil {
			result = append(result, tag)
		}
	}
	return result, nil
}

// syncTags 在 ctx 下先写全部 ids 的真实标签编辑锁，再投递原 SidecarWrite；队列失败保留实际已写状态。
func (s *Tags) syncTags(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if e := s.store.RefreshAssetTags(ctx, id); e != nil {
			return e
		}
	}
	for _, id := range ids {
		if _, e := s.jobs.WriteSidecar(ctx, id); e != nil {
			return e
		}
	}
	return nil
}

// Update 在 ctx 下为 actor 改 id 的 name/color，空名称按原行为忽略；重命名子树后同步受影响资产旁车。
func (s *Tags) Update(ctx context.Context, actor domain.Actor, id string, patch domain.TagPatch) (domain.Tag, error) {
	if e := s.requireTag(ctx, actor, id, "tag.update"); e != nil {
		return domain.Tag{}, e
	}
	tag, e := s.store.Tag(ctx, id)
	if e != nil {
		return domain.Tag{}, e
	}
	value := tag.Value
	if patch.Name != nil && *patch.Name != "" {
		parts := strings.Split(value, "/")
		parts[len(parts)-1] = *patch.Name
		value = strings.Join(parts, "/")
	}
	ids := []string{}
	if value != tag.Value {
		ids, e = s.store.DescendantTagAssets(ctx, id)
		if e != nil {
			return domain.Tag{}, e
		}
	}
	updated, e := s.store.UpdateTag(ctx, id, value, patch.Color, patch.SetColor)
	if e != nil {
		return domain.Tag{}, e
	}
	if e = s.syncTags(ctx, ids); e != nil {
		return domain.Tag{}, e
	}
	return updated, nil
}

// Delete 在 ctx 下删除 actor 的 id 和子树后，同步原闭包内所有关联资产的实际剩余标签。
func (s *Tags) Delete(ctx context.Context, actor domain.Actor, id string) error {
	if e := s.requireTag(ctx, actor, id, "tag.delete"); e != nil {
		return e
	}
	ids, e := s.store.DescendantTagAssets(ctx, id)
	if e != nil {
		return e
	}
	if e = s.store.DeleteTag(ctx, id); e != nil {
		return e
	}
	return s.syncTags(ctx, ids)
}

// mutableIDs 在 ctx 下计算 actor 可改的 ids，PIN 仅放开本人 locked 资产，API Key 不继承会话解锁。
func (s *Tags) mutableIDs(ctx context.Context, actor domain.Actor, ids []string) ([]string, error) {
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	return s.mutable.MutableAssetIDs(ctx, actor.User.ID, ids, elevated)
}

// Assets 在 ctx 下为 actor 的标签 id 逐项添加/移除 ids，保留输入顺序、重复与权限错误。remove 只需标签所有权。
func (s *Tags) Assets(ctx context.Context, actor domain.Actor, id string, ids []string, remove bool) ([]domain.BulkIDResult, error) {
	if e := s.requireTag(ctx, actor, id, "tag.asset"); e != nil {
		return nil, e
	}
	attached, e := s.store.AttachedTagAssets(ctx, id, ids)
	if e != nil {
		return nil, e
	}
	existing := stringSet(attached)
	allowed := map[string]bool{}
	if !remove {
		notPresent := []string{}
		for _, asset := range ids {
			if !existing[asset] {
				notPresent = append(notPresent, asset)
			}
		}
		mutable, e := s.mutableIDs(ctx, actor, notPresent)
		if e != nil {
			return nil, e
		}
		allowed = stringSet(mutable)
	}
	results := make([]domain.BulkIDResult, 0, len(ids))
	changed := []string{}
	for _, asset := range ids {
		r := domain.BulkIDResult{ID: asset}
		if remove {
			if !existing[asset] {
				r.Error = "not_found"
			} else {
				r.Success = true
				delete(existing, asset)
			}
		} else {
			if existing[asset] {
				r.Error = "duplicate"
			} else if !allowed[asset] {
				r.Error = "no_permission"
			} else {
				r.Success = true
				existing[asset] = true
			}
		}
		results = append(results, r)
		if r.Success {
			changed = append(changed, asset)
		}
	}
	if remove {
		e = s.store.RemoveTagAssets(ctx, id, changed)
	} else {
		e = s.store.AddTagAssets(ctx, id, changed, tagOrigin(actor))
	}
	if e != nil {
		return nil, e
	}
	// 单项关联按原顺序逐资产写锁、排队再分派原 AssetTag；删除只有 AssetUntag，不触发该工作流。
	for _, asset := range changed {
		if e = s.syncTags(ctx, []string{asset}); e != nil {
			return nil, e
		}
		if !remove {
			if e = s.workflows.Trigger(ctx, actor.User.ID, asset, "AssetTagged"); e != nil {
				return nil, e
			}
		}
	}
	return results, nil
}

// BulkAssets 在 ctx 下过滤 actor 可管理的 tagIDs 和可改 assetIDs，返回新增关系数，不把既有关系重复计数。
func (s *Tags) BulkAssets(ctx context.Context, actor domain.Actor, tagIDs, assetIDs []string) (int, error) {
	tags, e := s.store.OwnedTagIDs(ctx, actor.User.ID, tagIDs)
	if e != nil {
		return 0, e
	}
	assets, e := s.mutableIDs(ctx, actor, assetIDs)
	if e != nil {
		return 0, e
	}
	inserted, e := s.store.BulkTagAssets(ctx, tags, assets, tagOrigin(actor))
	if e != nil {
		return 0, e
	}
	seen := map[string]bool{}
	for _, id := range inserted {
		if seen[id] {
			continue
		}
		seen[id] = true
		if e = s.syncTags(ctx, []string{id}); e != nil {
			return 0, e
		}
		if e = s.workflows.Trigger(ctx, actor.User.ID, id, "AssetTagged"); e != nil {
			return 0, e
		}
	}
	return len(inserted), nil
}

func tagOrigin(actor domain.Actor) string {
	if actor.Key != nil {
		return "api"
	}
	if actor.Session != nil {
		return "manual"
	}
	return "rule"
}

func (s *Tags) Usage(ctx context.Context, actor domain.Actor) ([]domain.TagUsage, error) {
	return s.store.TagUsage(ctx, actor.User.ID)
}

func (s *Tags) Rules(ctx context.Context, a domain.Actor) ([]domain.TagRule, error) {
	return s.store.ListTagRules(ctx, a.User.ID)
}
func (s *Tags) PreviewRule(ctx context.Context, a domain.Actor, d domain.TagRuleDraft, save bool) (domain.TagRulePreview, error) {
	if err := s.requireTag(ctx, a, d.TagID, "tag.read"); err != nil {
		return domain.TagRulePreview{}, err
	}
	return s.store.PreviewTagRule(ctx, a.User.ID, d, save)
}
func (s *Tags) ChangeRule(ctx context.Context, a domain.Actor, id, action string) error {
	return s.store.ChangeTagRule(ctx, a.User.ID, id, action)
}
func (s *Tags) RuleResults(ctx context.Context, a domain.Actor, id, after string, pending bool) ([]string, error) {
	return s.store.TagRuleResults(ctx, a.User.ID, id, after, pending)
}
func (s *Tags) RuleProgress(ctx context.Context) (domain.TagRuleProgress, error) {
	return s.store.TagRuleProgress(ctx)
}

func (s *Tags) Discover(ctx context.Context, a domain.Actor) (domain.TagDiscovery, error) {
	return s.store.DiscoverTags(ctx, a.User.ID)
}
