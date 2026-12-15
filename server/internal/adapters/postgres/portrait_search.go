package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"slices"
)

// 在排名、计数、分页之前取交集。构图只属于本人时间线，仍走原有图库授权及条件树。
func (s *MediaStore) portraitConditions(ctx context.Context, owner string, q domain.StructuredSearch) (searchSQL, error) {
	var layouts, shots []string
	var ordinary []domain.SearchCondition
	for _, c := range q.Filter.Conditions {
		switch c.Field {
		case "forkPlacement", "forkShot":
			if c.Operator != "in" || len(c.Value.Texts) == 0 {
				return searchSQL{}, errors.New("invalid portrait filter")
			}
			if c.Field == "forkPlacement" {
				layouts = c.Value.Texts
			} else {
				shots = c.Value.Texts
			}
		default:
			ordinary = append(ordinary, c)
		}
	}
	if layouts == nil && shots == nil {
		return structuredSearchConditions(owner, q)
	}
	q.Filter.Conditions = ordinary
	b, err := structuredSearchConditions(owner, q)
	if err != nil {
		return b, err
	}
	if s.Portraits == nil {
		return b, errors.New("portrait index unavailable")
	}
	items, err := s.Portraits(owner)
	if err != nil {
		return b, err
	}
	ids := make([]string, 0, len(items))
	for id, p := range items {
		matches := layouts == nil || slices.Contains(layouts, p.Placement)
		shotOK := shots == nil || slices.Contains(shots, p.Shot)
		zoneGuide := p.Guide
		if zoneGuide != nil && zoneGuide.Scenic != nil && slices.Contains(shots, zoneGuide.Scenic.Scale) {
			zoneGuide = zoneGuide.Scenic
		}
		if !matches && zoneGuide != nil {
			for _, zone := range zoneGuide.Zones() {
				if slices.Contains(layouts, zone) {
					matches = true
					break
				}
			}
		}
		for g := p.Guide; g != nil; g = g.Scenic {
			shotOK = shotOK || g.Scale != "" && slices.Contains(shots, g.Scale)
			for _, tag := range g.Patterns {
				matches = matches || slices.Contains(layouts, tag)
			}
			matches = matches || slices.Contains(layouts, g.Layout) || g.Aligned && slices.Contains(layouts, g.Layout+"On")
		}
		if matches && shotOK {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		versions, err := s.FramingVersions(ctx, owner, ids)
		if err != nil {
			return b, err
		}
		ids = slices.DeleteFunc(ids, func(id string) bool { return versions[id] == "" || versions[id] != items[id].Version })
	}
	b.conditions = append(b.conditions, `asset."ownerId"=`+b.bind(owner)+`::uuid AND asset.visibility='timeline' AND asset.status='active' AND asset."deletedAt" IS NULL AND NOT asset."isOffline" AND asset.id=ANY(`+b.bind(ids)+`::uuid[])`)
	return b, nil
}
