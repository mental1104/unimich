package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

// SceneStacks 按发布顺序处理只读外层分组，清单、授权和资产有效性分别核验，不更改媒体。
type SceneStacks struct {
	configured bool
	evidence   ports.SceneEvidence
	store      ports.SceneStackStore
}

// NewSceneStacks 注入固定配置、证据读取器及真实 store；构造不读取文件或建立资产关系。
func NewSceneStacks(configured bool, evidence ports.SceneEvidence, store ports.SceneStackStore) *SceneStacks {
	return &SceneStacks{configured, evidence, store}
}

// Query 在 ctx 下返回 actor 桶内完整有效的组；先对所有候选成员统一授权，再执行 owner/状态检查。
// 同一照片只属于第一个有效分组，失败组不消耗成员；不完整组不触发无关资源授权。
func (s *SceneStacks) Query(ctx context.Context, actor domain.Actor, ids []string) (domain.SceneStackReply, error) {
	out := domain.SceneStackReply{Available: s.configured && actor.SharedLink == nil, Groups: []domain.SceneStackGroup{}}
	if !out.Available || len(ids) == 0 {
		return out, nil
	}
	manifest, e := s.evidence.ReadSceneManifest(ctx, actor.User.ID)
	if e != nil {
		return out, e
	}
	if manifest == nil {
		out.Available = false
		return out, nil
	}
	requested := stringSet(ids)
	candidates := []domain.SceneEvidenceGroup{}
	relevant := []string{}
	seen := map[string]bool{}
	for _, group := range manifest.Groups {
		unique := map[string]bool{}
		cover := false
		complete := true
		for _, m := range group.Members {
			if unique[m.ID] || !requested[m.ID] {
				complete = false
			}
			unique[m.ID] = true
			cover = cover || m.ID == group.CoverID
		}
		if !cover || !complete {
			continue
		}
		candidates = append(candidates, group)
		for _, m := range group.Members {
			if !seen[m.ID] {
				seen[m.ID] = true
				relevant = append(relevant, m.ID)
			}
		}
	}
	if len(relevant) == 0 {
		return out, nil
	}
	allowed, e := s.store.SceneReadableIDs(ctx, actor, relevant)
	if e != nil {
		return out, e
	}
	permissions := stringSet(allowed)
	for _, id := range relevant {
		if !permissions[id] {
			return out, fault(domain.Invalid, "Not found or no asset.read access")
		}
	}
	rows, e := s.store.SceneAssets(ctx, relevant)
	if e != nil {
		return out, e
	}
	current := map[string]domain.SceneAsset{}
	for _, a := range rows {
		current[a.ID] = a
	}
	used := map[string]bool{}
	for _, group := range candidates {
		valid := true
		members := make([]string, 0, len(group.Members))
		for _, m := range group.Members {
			a, exists := current[m.ID]
			stamp, parsed := sceneTimestamp(m.UpdatedAt)
			sameStack := a.StackID == nil && m.StackID == nil || a.StackID != nil && m.StackID != nil && *a.StackID == *m.StackID
			if !exists || used[m.ID] || a.OwnerID != actor.User.ID || a.Type != "IMAGE" || a.Visibility != "timeline" || a.Deleted || a.Offline || !sameStack || !parsed || a.UpdatedAt.UnixMilli() != stamp.UnixMilli() {
				valid = false
				break
			}
			members = append(members, m.ID)
		}
		if !valid {
			continue
		}
		for _, id := range members {
			used[id] = true
		}
		out.Groups = append(out.Groups, domain.SceneStackGroup{ID: group.ID, CoverID: group.CoverID, Members: members})
	}
	return out, nil
}

// sceneTimestamp 读取清单常用 Date.parse 日期，按毫秒比较；无法解析的文本使组展开，不报错或补造时间。
func sceneTimestamp(value string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02", time.RFC1123, time.RFC1123Z, "Mon Jan 02 2006 15:04:05 GMT-0700 (MST)"} {
		if t, e := time.Parse(layout, value); e == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func (s *SceneStacks) Progress(ctx context.Context) domain.SceneProgress {
	if !s.configured {
		return domain.SceneProgress{}
	}
	return s.evidence.ReadSceneProgress(ctx)
}

func (s *SceneStacks) Versions(ctx context.Context, actor domain.Actor, ids []string) ([]string, error) {
	if actor.SharedLink != nil || len(ids) == 0 {
		return []string{}, nil
	}
	return s.store.PhotoVersionStacks(ctx, actor.User.ID, ids)
}
