package application

import (
	"context"
	"strings"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type Framing struct {
	assets ports.FramingAssets
	index  ports.FramingIndex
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
	if len(rows) == 0 {
		return page, nil
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		if domain.ValidSceneUUID(r.ID) {
			ids = append(ids, r.ID)
		}
	}
	current, err := s.assets.FramingVersions(ctx, actor.User.ID, ids)
	if err != nil {
		return page, err
	}
	for i, r := range rows {
		if r.Version == "" || current[r.ID] != r.Version {
			continue
		}
		if len(page.Items) == q.Limit {
			if next := q.Offset + i; next <= framingMaxOffset {
				page.NextOffset = &next
			}
			return page, nil
		}
		page.Items = append(page.Items, r)
	}
	if next := q.Offset + len(rows); len(rows) > take && next <= framingMaxOffset {
		page.NextOffset = &next
	}
	return page, nil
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
	return entry, nil
}

func (s *Framing) PhotographyProgress(ctx context.Context) ports.PhotographyProgress {
	return s.index.PhotographyProgress(ctx)
}
