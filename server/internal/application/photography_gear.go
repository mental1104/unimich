package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"maps"
	"slices"
	"strings"
	"time"
)

func (s *Framing) Gear(ctx context.Context, actor domain.Actor) (ports.Gear, error) {
	if err := framingAccess(actor); err != nil {
		return ports.Gear{}, err
	}
	store, ok := s.assets.(ports.GearStore)
	if !ok {
		return ports.Gear{}, fault(domain.Unavailable, "Camera registry unavailable")
	}
	return store.Gear(ctx, actor.User.ID)
}

func (s *Framing) Register(ctx context.Context, actor domain.Actor, g ports.Gear) (ports.Gear, error) {
	if err := framingAccess(actor); err != nil {
		return ports.Gear{}, err
	}
	store, ok := s.assets.(ports.GearStore)
	if !ok {
		return ports.Gear{}, fault(domain.Unavailable, "Camera registry unavailable")
	}
	invalid := fault(domain.Invalid, "Invalid camera settings")
	if g.Cameras == nil || len(g.Cameras) > 256 {
		return ports.Gear{}, invalid
	}
	seen := map[string]bool{}
	for i := range g.Cameras {
		c := &g.Cameras[i]
		c.Name = strings.TrimSpace(c.Name)
		if strings.TrimSpace(c.Model) == "" || len(c.Model) > 256 || seen[c.Model] || len(c.Name) > 128 || len(c.Exclude) > 512 || !slices.Contains([]string{"", "full", "aps", "mft", "medium", "other"}, c.Format) {
			return ports.Gear{}, invalid
		}
		seen[c.Model] = true
		for _, d := range []string{c.From, c.To} {
			if d != "" {
				if _, err := time.Parse("2006-01-02", d); err != nil || strings.HasPrefix(d, "0000") {
					return ports.Gear{}, invalid
				}
			}
		}
		if c.To != "" && c.From > c.To {
			return ports.Gear{}, invalid
		}
		for _, l := range c.Exclude {
			if l == "" || len(l) > 256 {
				return ports.Gear{}, invalid
			}
		}
	}
	previous := g.Revision
	g.Revision = domain.NewFutoUUID()
	saved, err := store.ReplaceGear(ctx, actor.User.ID, previous, g)
	if err != nil {
		return ports.Gear{}, err
	}
	if !saved {
		return ports.Gear{}, fault(domain.Conflict, "Camera settings changed; reload")
	}
	if s.reports != nil {
		s.reports.schedule(actor.User.ID, true)
	}
	return g, nil
}

func (s *Framing) DiscoverGear(ctx context.Context, actor domain.Actor) ([]ports.CameraCandidate, error) {
	if err := framingAccess(actor); err != nil {
		return nil, err
	}
	source, ok := s.assets.(ports.ResearchAssets)
	if !ok {
		return nil, fault(domain.Unavailable, "Camera catalog unavailable")
	}
	select {
	case researchSlot <- struct{}{}:
		defer func() { <-researchSlot }()
	default:
		return nil, fault(domain.Unavailable, "Photography query busy")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	models := map[string]*ports.CameraCandidate{}
	err := source.ScanResearch(ctx, actor.User.ID, ports.ResearchScope{}, nil, "", "", func(batch []ports.ResearchPhoto) error {
		for _, p := range batch {
			model, _ := p.Values["camera"].(string)
			if model == "" || !domain.HasCaptureExposure(p.Aperture, p.Shutter) {
				continue
			}
			c := models[model]
			if c == nil {
				c = &ports.CameraCandidate{Model: model, Lenses: []string{}}
				models[model] = c
			}
			c.Count++
			day, _ := p.Values["day"].(string)
			if c.First == "" || day < c.First {
				c.First = day
			}
			if day > c.Last {
				c.Last = day
			}
			if lens, ok := p.Values["lens"].(string); ok && lens != "" && !slices.Contains(c.Lenses, lens) {
				c.Lenses = append(c.Lenses, lens)
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	list := make([]ports.CameraCandidate, 0, len(models))
	for _, c := range models {
		slices.Sort(c.Lenses)
		list = append(list, *c)
	}
	slices.SortFunc(list, func(a, b ports.CameraCandidate) int {
		if a.Count == b.Count {
			return strings.Compare(a.Model, b.Model)
		}
		return b.Count - a.Count
	})
	return list, nil
}

type registered map[string]ports.Camera

func cameras(g ports.Gear) registered {
	set := registered{}
	for _, c := range g.Cameras {
		set[c.Model] = c
	}
	return set
}
func (set registered) accepts(p ports.ResearchPhoto) bool {
	model, _ := p.Values["camera"].(string)
	c, ok := set[model]
	if !ok || model == "" || !domain.HasCaptureExposure(p.Aperture, p.Shutter) {
		return false
	}
	day, _ := p.Values["day"].(string)
	lens, _ := p.Values["lens"].(string)
	return (c.From == "" || day >= c.From) && (c.To == "" || day != "" && day <= c.To) && !slices.Contains(c.Exclude, lens)
}

func (set registered) scope() ports.ResearchScope {
	return ports.ResearchScope{Models: slices.Collect(maps.Keys(set))}
}
