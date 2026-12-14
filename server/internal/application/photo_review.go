package application

import (
	"context"
	"errors"
	"strings"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

func (s *Framing) Reviews(ctx context.Context, actor domain.Actor, q ports.ReviewQuery) (ports.ReviewPage, error) {
	var page ports.ReviewPage
	if err := framingAccess(actor); err != nil {
		return page, err
	}
	if (q.Filter != "all" && q.Filter != "scenes" && !ports.ReviewRole(q.Filter) && !ports.ReviewLight(q.Filter)) ||
		q.Offset < 0 || q.Offset > framingMaxOffset || q.Limit < 1 || q.Limit > 100 {
		return page, fault(domain.Invalid, "Invalid review query")
	}
	rows, err := s.index.ReviewCandidates(ctx, actor.User.ID, q, q.Limit*3+1)
	if err != nil {
		return page, fault(domain.Unavailable, "Review index unavailable")
	}
	page.Items, page.NextOffset, err = visibleFraming(ctx, s.assets, actor.User.ID, rows, q.Offset, q.Limit,
		func(i int) (string, string) { return rows[i].ID, rows[i].Version })
	return page, err
}

// 只有当前可见且已分析的版本才能纠正。人工点保存为照片坐标，重跑时不依赖对象顺序。
func (s *Framing) Review(ctx context.Context, actor domain.Actor, id string, c *ports.ReviewCorrection) (ports.ReviewEntry, error) {
	var zero ports.ReviewEntry
	if err := framingAccess(actor); err != nil {
		return zero, err
	}
	if !domain.ValidSceneUUID(id) {
		return zero, fault(domain.Invalid, "Invalid photo ID")
	}
	if c != nil && (c.Version == "" || (c.Choice != nil && !c.Choice.Valid())) {
		return zero, fault(domain.Invalid, "Invalid review correction")
	}
	owner := actor.User.ID
	id = strings.ToLower(id)
	current, err := s.assets.FramingVersions(ctx, owner, []string{id})
	if err != nil {
		return zero, err
	}
	version := current[id]
	if version == "" {
		return zero, fault(domain.Missing, "Review not found")
	}
	if c != nil && c.Version != version {
		return zero, fault(domain.Conflict, "Photo version changed")
	}
	entry, err := s.index.ReadReview(ctx, owner, id, version)
	if errors.Is(err, ports.ErrNotFound) {
		return zero, fault(domain.Missing, "Review not found")
	}
	if err != nil || entry.ID != id || entry.Version != version {
		return zero, fault(domain.Unavailable, "Review index unavailable")
	}
	if c != nil {
		if err = s.index.SaveChoice(ctx, owner, id, version, c.Choice); err != nil {
			return zero, fault(domain.Unavailable, "Review feedback unavailable")
		}
		entry.Choice = c.Choice
	}
	return entry, nil
}
