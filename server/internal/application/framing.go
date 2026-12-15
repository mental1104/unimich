package application

import (
	"context"
	"strings"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type Framing struct {
	assets    ports.FramingAssets
	index     ports.FramingIndex
	reports   *reportQueue
	portraits ports.PortraitLookup
}

func NewFraming(assets ports.FramingAssets, index ports.FramingIndex) *Framing {
	return &Framing{assets: assets, index: index}
}

func framingAccess(actor domain.Actor) error {
	if actor.User.ID == "" || actor.SharedLink != nil {
		return fault(domain.Forbidden, "Owner required")
	}
	return nil
}

const framingMaxOffset = 1_000_000

// List 的 offset 指向快照候选位次。过期项也推进游标，每页只查一次 PostgreSQL。
func (s *Framing) List(ctx context.Context, actor domain.Actor, q ports.FramingQuery) (ports.FramingPage, error) {
	page := ports.FramingPage{Items: []ports.FramingEntry{}}
	if err := framingAccess(actor); err != nil {
		return page, err
	}
	if (q.Topic != "snow" && q.Topic != "portrait") || (q.Mode != "featured" && q.Mode != "all" && q.Mode != "review") ||
		q.Offset < 0 || q.Offset > framingMaxOffset || q.Limit < 1 || q.Limit > 100 {
		return page, fault(domain.Invalid, "Invalid framing query")
	}
	take := q.Limit * 3
	rows, err := s.index.Candidates(ctx, actor.User.ID, q, take+1)
	if err != nil {
		return page, fault(domain.Unavailable, "Framing index unavailable")
	}
	page.Items, page.NextOffset, err = visibleFraming(ctx, s.assets, actor.User.ID, rows, q.Offset, q.Limit,
		func(i int) (string, string) { return rows[i].ID, rows[i].Version })
	return page, err
}

// 两类快照共用同一套可见性、版本和翻页约束。每批最多检查三页外加一条候选。
func visibleFraming[T any](ctx context.Context, assets ports.FramingAssets, owner string, rows []T, offset, limit int, key func(int) (string, string)) ([]T, *int, error) {
	items := make([]T, 0, limit)
	if len(rows) == 0 {
		return items, nil, nil
	}
	ids := make([]string, 0, len(rows))
	for i := range rows {
		id, _ := key(i)
		if domain.ValidSceneUUID(id) {
			ids = append(ids, id)
		}
	}
	current, err := assets.FramingVersions(ctx, owner, ids)
	if err != nil {
		return items, nil, err
	}
	for i, r := range rows {
		id, version := key(i)
		if version == "" || current[id] != version {
			continue
		}
		if len(items) == limit {
			if next := offset + i; next <= framingMaxOffset {
				return items, &next, nil
			}
			return items, nil, nil
		}
		items = append(items, r)
	}
	if next := offset + len(rows); len(rows) > limit*3 && next <= framingMaxOffset {
		return items, &next, nil
	}
	return items, nil, nil
}

// Batch 只使用当前账号可见的版本。探索专题成员不受复盘的精选分数限制。
func (s *Framing) Batch(ctx context.Context, actor domain.Actor, ids []string) ([]ports.FramingEntry, error) {
	if err := framingAccess(actor); err != nil {
		return nil, err
	}
	if len(ids) < 1 || len(ids) > 200 {
		return nil, fault(domain.Invalid, "Invalid framing batch size")
	}
	seen := make(map[string]bool, len(ids))
	normalized := make([]string, len(ids))
	for i, id := range ids {
		if !domain.ValidSceneUUID(id) {
			return nil, fault(domain.Invalid, "Invalid photo ID")
		}
		id = strings.ToLower(id)
		if seen[id] {
			return nil, fault(domain.Invalid, "Duplicate photo ID")
		}
		seen[id] = true
		normalized[i] = id
	}
	owner := actor.User.ID
	current, err := s.assets.FramingVersions(ctx, owner, normalized)
	if err != nil {
		return nil, err
	}
	keys := make([]ports.FramingKey, 0, len(normalized))
	for _, id := range normalized {
		if version := current[id]; version != "" {
			keys = append(keys, ports.FramingKey{ID: id, Version: version})
		}
	}
	if len(keys) == 0 {
		return []ports.FramingEntry{}, nil
	}
	items, err := s.index.ReadBatch(ctx, owner, keys)
	if err != nil {
		return nil, fault(domain.Unavailable, "Framing index unavailable")
	}
	return items, nil
}

// Photo 允许对尚未分析的照片作标记。反馈按当前版本写入，旧快照和旧标签都不继承。
func (s *Framing) Photo(ctx context.Context, actor domain.Actor, id string, c *ports.FramingCorrection) (ports.FramingEntry, error) {
	var zero ports.FramingEntry
	if err := framingAccess(actor); err != nil {
		return zero, err
	}
	if !domain.ValidSceneUUID(id) {
		return zero, fault(domain.Invalid, "Invalid photo ID")
	}
	id = strings.ToLower(id)
	if c != nil {
		if (c.Topic != "snow" && c.Topic != "portrait") || (c.Label == "" && !c.ManualSet) ||
			(c.Manual != nil && !(c.ManualSet && c.Manual.X >= 0 && c.Manual.X <= 1 && c.Manual.Y >= 0 && c.Manual.Y <= 1)) {
			return zero, fault(domain.Invalid, "Invalid framing correction")
		}
		switch c.Label {
		case "", "yes", "no", "unsure", "example", "reset":
		default:
			return zero, fault(domain.Invalid, "Invalid framing label")
		}
	}
	owner := actor.User.ID
	current, err := s.assets.FramingVersions(ctx, owner, []string{id})
	if err != nil {
		return zero, err
	}
	version := current[id]
	if version == "" {
		return zero, fault(domain.Missing, "Photo not found")
	}
	if c != nil {
		if c.Version != "" && c.Version != version {
			return zero, fault(domain.Conflict, "Photo version changed")
		}
		if err = s.index.Save(ctx, owner, id, version, *c); err != nil {
			return zero, fault(domain.Unavailable, "Framing feedback unavailable")
		}
	}
	entry, err := s.index.Read(ctx, owner, id, version)
	if err != nil {
		return zero, fault(domain.Unavailable, "Framing index unavailable")
	}
	if s.portraits != nil && c == nil {
		if items, lookupErr := s.portraits(owner); lookupErr == nil {
			if p, ok := items[id]; ok && p.Version == version {
				entry.PortraitGuide = p.Guide
			}
		}
	}
	return entry, nil
}

func (s *Framing) PhotographyProgress(ctx context.Context) ports.PhotographyProgress {
	return s.index.PhotographyProgress(ctx)
}
