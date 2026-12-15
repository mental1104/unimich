package application

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"maps"
	"sync"
	"time"
)

// 每账号一个运行项；持久登记是重启后的待办来源。忙时让前台分析先行。
type reportQueue struct {
	mu     sync.Mutex
	jobs   chan string
	active map[string]bool
	dirty  map[string]bool
	failed map[string]time.Time
}

func (s *Framing) StartReports(ctx context.Context) {
	src, ok := s.assets.(ports.ReportSource)
	_, hasStore := s.index.(ports.ReportStore)
	_, hasIndex := s.index.(ports.ResearchIndex)
	_, hasGear := s.assets.(ports.GearStore)
	_, hasAssets := s.assets.(ports.ResearchAssets)
	if !ok || !hasStore || !hasIndex || !hasGear || !hasAssets {
		return
	}
	q := &reportQueue{jobs: make(chan string, 64), dirty: map[string]bool{}, active: map[string]bool{}, failed: map[string]time.Time{}}
	s.reports = q
	go func() {
		tick := time.NewTicker(15 * time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				owners, err := src.RegisteredOwners(ctx)
				if err == nil {
					for _, id := range owners {
						q.schedule(id, false)
					}
				}
			case id := <-q.jobs:
				run, cancel := context.WithTimeout(ctx, 90*time.Second)
				err := s.refreshReport(run, id)
				cancel()
				q.mu.Lock()
				delete(q.active, id)
				if err != nil {
					q.failed[id] = time.Now()
				} else {
					delete(q.failed, id)
				}
				again := q.dirty[id]
				delete(q.dirty, id)
				q.mu.Unlock()
				if again {
					q.schedule(id, true)
				}
			}
		}
	}()
}
func (q *reportQueue) schedule(id string, changed bool) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.active[id] {
		if changed {
			q.dirty[id] = true
		}
		return true
	}
	if !changed && time.Since(q.failed[id]) < 15*time.Second {
		return false
	}
	select {
	case q.jobs <- id:
		q.active[id] = true
		return true
	default:
		return false
	}
}

func (s *Framing) reportStamps(ctx context.Context, id string, g ports.Gear) (map[string]string, error) {
	models := make([]string, 0, len(g.Cameras))
	for _, c := range g.Cameras {
		models = append(models, c.Model)
	}
	keys, err := s.assets.(ports.ReportSource).ResearchStamps(ctx, id, models)
	if err != nil {
		return nil, err
	}
	rev := s.index.(ports.ReportStore).ResearchRevision()
	for _, c := range g.Cameras {
		b, _ := json.Marshal(c)
		keys[c.Model] = fmt.Sprintf("%x", sha256.Sum256([]byte("portrait-v3:"+keys[c.Model]+":"+rev+":"+string(b))))
	}
	return keys, nil
}

func (s *Framing) Report(ctx context.Context, a domain.Actor) (*ports.GearReport, error) {
	g, err := s.Gear(ctx, a)
	if err != nil {
		return nil, err
	}
	if len(g.Cameras) == 0 {
		return &ports.GearReport{Revision: g.Revision, Reports: map[string]*ports.CameraReport{}}, nil
	}
	store, ok := s.index.(ports.ReportStore)
	if !ok || s.reports == nil {
		return nil, fault(domain.Unavailable, "Reports unavailable")
	}
	r, err := store.ReadReport(a.User.ID)
	if err != nil {
		return nil, err
	}
	if g.Revision == r.Revision {
		keys, err := s.reportStamps(ctx, a.User.ID, g)
		if err != nil {
			return nil, err
		}
		if maps.Equal(keys, r.Stamps) {
			latest, err := s.Gear(ctx, a)
			if err != nil {
				return nil, err
			}
			if latest.Revision == g.Revision {
				return &r, nil
			}
		}
	}
	if !s.reports.schedule(a.User.ID, false) {
		return nil, fault(domain.Unavailable, "Report not ready")
	}
	return nil, nil
}

func (s *Framing) refreshReport(ctx context.Context, id string) error {
	store := s.index.(ports.ReportStore)
	source := s.assets.(ports.ResearchAssets)
	g, err := s.assets.(ports.GearStore).Gear(ctx, id)
	if err != nil {
		return err
	}
	if len(g.Cameras) == 0 {
		return store.PublishReport(id, ports.GearReport{})
	}
	old, err := store.ReadReport(id)
	if err != nil {
		return err
	}
	stamps, err := s.reportStamps(ctx, id, g)
	if err != nil {
		return err
	}
	if g.Revision == old.Revision && maps.Equal(stamps, old.Stamps) {
		return nil
	}
	r := ports.GearReport{Revision: g.Revision, Reports: map[string]*ports.CameraReport{}, Stamps: stamps}
	changed := cameras(g)
	for _, c := range g.Cameras {
		if old.Stamps[c.Model] == stamps[c.Model] && old.Reports[c.Model] != nil {
			r.Reports[c.Model] = old.Reports[c.Model]
			delete(changed, c.Model)
		} else {
			r.Reports[c.Model] = &ports.CameraReport{Years: map[string]*ports.GearYear{}}
		}
	}
	if len(changed) > 0 {
		select {
		case researchSlot <- struct{}{}:
			defer func() { <-researchSlot }()
		case <-ctx.Done():
			return ctx.Err()
		}
		reader, err := s.index.(ports.ResearchIndex).OpenResearch(ctx)
		if err != nil {
			return err
		}
		defer reader.Close()
		count := 0
		err = source.ScanResearch(ctx, id, changed.scope(), []string{"focal", "iso", "aperture", "ev"}, "", "", func(batch []ports.ResearchPhoto) error {
			keys := []ports.FramingKey{}
			for _, p := range batch {
				if changed.accepts(p) {
					keys = append(keys, ports.FramingKey{ID: p.ID, Version: p.Version})
				}
			}
			if len(keys) == 0 {
				return ctx.Err()
			}
			count += len(keys)
			if count > 500000 {
				return fault(domain.Unavailable, "Research library limit exceeded")
			}
			extra, err := readResearchBatch(ctx, reader, id, keys, true)
			if err != nil {
				return err
			}
			for _, p := range batch {
				if changed.accepts(p) {
					v := p.Values
					researchEnrich(v, extra[p.ID])
					v["guide"] = portraitGuide(v, extra[p.ID])
					outlineMetrics(v, extra[p.ID], "", nil)
					v["shutter"] = researchShutter(p.Shutter)
					for _, key := range []string{"focal", "iso"} {
						if n, ok := researchNumber(v[key]); !ok || n <= 0 {
							delete(v, key)
						}
					}
					addReport(r.Reports[v["camera"].(string)], v)
				}
			}
			return ctx.Err()
		})
		if err != nil {
			return err
		}
	}
	after, err := s.reportStamps(ctx, id, g)
	if err != nil {
		return err
	}
	latest, err := s.assets.(ports.GearStore).Gear(ctx, id)
	if err != nil {
		return err
	}
	if latest.Revision != g.Revision || !maps.Equal(stamps, after) {
		return fault(domain.Conflict, "Report input changed")
	}
	return store.PublishReport(id, r)
}

func addReport(report *ports.CameraReport, v map[string]any) {
	day, _ := v["day"].(string)
	year := researchBucket("year", v["year"])
	y := report.Years[year]
	if y == nil {
		y = &ports.GearYear{Days: map[string]bool{}, Rows: map[string]map[string]ports.PhotoCounts{}}
		report.Years[year] = y
	}
	if len(day) >= 10 {
		y.Days[day] = true
		v["month"] = day[:7]
	}
	if v["subjectX"] != nil && v["subjectY"] != nil {
		v["position"] = researchBucket("subjectX", v["subjectX"]) + ":" + researchBucket("subjectY", v["subjectY"])
	}
	rating, _ := researchNumber(v["rating"])
	add := func(key, bucket string) {
		if y.Rows[key] == nil {
			y.Rows[key] = map[string]ports.PhotoCounts{}
		}
		c := y.Rows[key][bucket]
		c.Total++
		if v["favorite"] == "yes" {
			c.Favorites++
		}
		if rating >= 1 && rating <= 5 {
			c.Rated++
			if rating >= 4 {
				c.High++
			}
		}
		y.Rows[key][bucket] = c
	}

	// 仅对人像的三分线、轮廓与留白保留景别和焦段交叉统计，沿用查图分桶。
	var prefixes []string
	if v["topic"] == "portrait" || v["topic"] == "snow+portrait" {
		shots := []string{"all"}
		if shot, ok := v["shot"].(string); ok && (shot == "waist" || shot == "full" || shot == "environment" || shot == "staffage" || shot == "group") {
			shots = append(shots, shot)
		}
		focal := researchBucket("focal", v["focal"])
		for _, shot := range shots {
			prefix := "portrait/" + shot + "/"
			prefixes = append(prefixes, prefix+"all/")
			if focal != researchMissing {
				prefixes = append(prefixes, prefix+focal+"/")
			}
		}
		for _, prefix := range prefixes {
			add(prefix+"camera", researchBucket("camera", v["camera"]))
		}
	}
	increment := func(key, bucket string) {
		add(key, bucket)
		for _, prefix := range prefixes {
			add(prefix+key, bucket)
		}
	}
	for _, key := range []string{"portraitLayout", "portraitJoint", "portraitLesson"} {
		if b, ok := v[key].(string); ok {
			increment(key, b)
		}
	}
	if g, _ := v["guide"].(*ports.PortraitGuide); g != nil {
		if g.Point {
			for _, tag := range g.Patterns {
				increment("portraitPattern", tag)
			}
		}
		// 环境景别独立计数，避免全身照片在总数中出现两次。
		if s := g.Scenic; s != nil {
			bands := []string{"all"}
			if focal := researchBucket("focal", v["focal"]); focal != researchMissing {
				bands = append(bands, focal)
			}
			for _, band := range bands {
				prefix := "portrait/" + s.Scale + "/" + band + "/"
				add(prefix+"camera", researchBucket("camera", v["camera"]))
				add(prefix+"portraitLayout", s.Layout)
				if s.Lesson != "" {
					add(prefix+"portraitLesson", s.Lesson)
				}
				for _, tag := range s.Patterns {
					add(prefix+"portraitPattern", tag)
				}
			}
		}
	}
	for _, key := range []string{"thirdLeft", "thirdRight", "thirdTop", "thirdBottom", "placement"} {
		bucket := researchBucket(key, v[key])
		increment(key, bucket)
		if bucket == researchMissing {
			continue
		}
		a, b := "marginLeft", "marginRight"
		if key == "thirdTop" || key == "thirdBottom" {
			a, b = "marginTop", "marginBottom"
		}
		first, _ := researchNumber(v[a])
		second, _ := researchNumber(v[b])
		side := "balanced"
		if first-second > 5+1e-8 {
			side = a
		} else if second-first > 5+1e-8 {
			side = b
		}
		increment(key+"Space", bucket+":"+side)
	}
	if cells, ok := v["coverage"].(outlineCells); ok {
		increment("coverage", "__valid")
		for i, hit := range cells {
			if hit {
				increment("coverage", cellID(i))
			}
		}
	} else {
		increment("coverage", researchMissing)
	}
	for _, key := range []string{"outlineLine", "outlineCross", "marginLeft", "marginRight", "marginTop", "marginBottom", "camera", "month", "lens", "focal", "iso", "shutter", "aperture", "subjectArea", "subjectX", "subjectY", "shot", "light", "subjectDelta", "thirds", "thirdsLine", "spaceTop", "bodyHeight", "ev", "hour", "position", "topic"} {
		add(key, researchBucket(key, v[key]))
	}
}
