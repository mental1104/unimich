package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"
)

// 摄影 DAG 的快照下游。独占构建，读请求只看已发布且来源一致的版本。
func (s *Framing) StartPortraitIndex(ctx context.Context) ports.PortraitLookup {
	store, ok := s.index.(ports.PortraitStore)
	if !ok {
		return nil
	}
	var current atomic.Pointer[ports.PortraitSnapshot]
	s.portraits = func(owner string) (map[string]ports.PortraitFeature, error) {
		v := current.Load()
		if v == nil || v.Revision != store.ResearchRevision() {
			return nil, fault(domain.Unavailable, "Portrait index updating")
		}
		return v.Owners[owner], nil
	}
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		old, err := store.LoadPortraits()
		if err == nil && old.Revision != "" && old.Revision == store.ResearchRevision() {
			current.Store(old)
		}
		for {
			rev := store.ResearchRevision()
			if rev != "" && (current.Load() == nil || current.Load().Revision != rev) {
				start := time.Now()
				run, cancel := context.WithTimeout(ctx, 3*time.Minute)
				next, n, err := buildPortraits(run, store, old, rev)
				cancel()
				if err == nil {
					old = next
					current.Store(next)
					slog.Info("Portrait DAG published", "updated", n, "elapsed_ms", time.Since(start).Milliseconds())
				} else if ctx.Err() == nil {
					slog.Warn("Portrait DAG deferred", "error", err)
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Minute):
					}
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return s.portraits
}
func buildPortraits(ctx context.Context, store ports.PortraitStore, old *ports.PortraitSnapshot, rev string) (*ports.PortraitSnapshot, int, error) {
	r, err := store.OpenResearch(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer r.Close()
	src, ok := r.(ports.PortraitInputs)
	if !ok {
		return nil, 0, errors.New("missing portrait inputs")
	}
	owners, err := src.PortraitSources(ctx)
	if err != nil {
		return nil, 0, err
	}
	count := 0
	for owner, items := range owners {
		keys := make([]ports.FramingKey, 0, len(items))
		for id, p := range items {
			if old != nil {
				prior := old.Owners[owner][id]
				if prior.Version == p.Version && prior.Digest == p.Digest {
					prior.Scene = p.Scene
					items[id] = prior
					continue
				}
			}
			keys = append(keys, p.FramingKey)
		}
		count += len(keys)
		for len(keys) > 0 {
			n := min(256, len(keys))
			batch, err := readResearchBatch(ctx, r, owner, keys[:n], true)
			if err != nil {
				return nil, 0, err
			}
			for _, key := range keys[:n] {
				e := batch[key.ID]
				v := map[string]any{}
				researchEnrich(v, e)
				p := items[key.ID]
				p.Guide = portraitGuide(v, e)
				p.Topic, _ = v["topic"].(string)
				p.Shot, _ = v["shot"].(string)
				if p.Topic != "portrait" && p.Topic != "snow+portrait" {
					delete(items, key.ID)
					continue
				}
				proof := &ports.PhotoEvidence{}
				outlineMetrics(v, e, "placement", proof)
				p.Placement, _ = v["placement"].(string)
				p.Axis = proof.Guide
				for i, field := range thirdFields {
					p.Thirds[i], _ = v[field].(string)
				}
				items[key.ID] = p
			}
			keys = keys[n:]
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if rev != store.ResearchRevision() {
		return nil, 0, fault(domain.Conflict, "Portrait sources changed")
	}
	next := &ports.PortraitSnapshot{Revision: rev, Owners: owners}
	return next, count, store.PublishPortraits(next)
}

func portraitQuery(q ports.ResearchQuery, need map[string]bool) bool {
	if (!guideField(q.X) && q.X != "placement" && !slices.Contains(thirdFields[:], q.X)) || q.Y != "" && q.Y != "shot" {
		return false
	}
	for id := range need {
		if guideField(id) || slices.Contains(thirdFields[:], id) {
			continue
		}
		switch id {
		case "", "placement", "shot", "scene", "topic", "camera", "year", "favorite", "rating", "focal", "lens":
		default:
			return false
		}
	}
	for _, f := range q.Filters {
		if f.Field == "topic" && f.Bucket == "portrait" {
			return true
		}
	}
	return false
}
func portraitMatches(p ports.PortraitFeature, filters []ports.ResearchFilter) bool {
	p.Guide = requestedGuide(p.Guide, filters)
	for _, f := range filters {
		var v string
		switch f.Field {
		case "portraitPattern":
			if p.Guide != nil && slices.Contains(p.Guide.Patterns, f.Bucket) {
				v = f.Bucket
			}
		case "portraitLayout", "portraitJoint", "portraitLesson":
			if p.Guide != nil {
				switch f.Field {
				case "portraitLayout":
					v = p.Guide.Layout
				case "portraitJoint":
					if p.Guide.Aligned {
						v = p.Guide.Layout + "On"
					}
				case "portraitLesson":
					v = p.Guide.Lesson
				}
			}
		case "shot":
			v = p.Shot
			if p.Guide != nil && p.Guide.Scale == f.Bucket {
				v = f.Bucket
			}
		case "placement":
			v = p.Placement
		case "scene":
			v = p.Scene
		default:
			i := slices.Index(thirdFields[:], f.Field)
			if i < 0 {
				continue
			}
			v = p.Thirds[i]
		}
		if v == "" {
			v = researchMissing
		}
		if v != f.Bucket {
			return false
		}
	}
	return true
}
