package application

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 所有摄影研究共用单槽，繁忙立即拒绝，不占满日常图库连接池。
var researchSlot = make(chan struct{}, 1)

func (s *Framing) ResearchFields() []ports.ResearchField { return slices.Clone(researchFields) }
func (s *Framing) Research(ctx context.Context, actor domain.Actor, q ports.ResearchQuery) (ports.ResearchResult, error) {
	out := ports.ResearchResult{Cells: []ports.ResearchCell{}, Photos: []ports.ResearchSample{}, Recipe: 1, Facets: map[string]map[string]int{}}
	if err := framingAccess(actor); err != nil {
		return out, err
	}
	for _, d := range []string{q.From, q.To} {
		if d != "" {
			if _, err := time.Parse("2006-01-02", d); err != nil {
				return out, fault(domain.Invalid, "Invalid research date")
			}
		}
	}
	if q.From != "" && q.To != "" && q.From > q.To {
		return out, fault(domain.Invalid, "Invalid research date range")
	}
	if q.Limit < 1 || q.Limit > 100 || q.Offset < 0 || q.Offset > 10000 || len(q.Filters) > 12 || len(q.Selection) > 2 || len(q.Seed) > 64 {
		return out, fault(domain.Invalid, "Invalid research query")
	}
	if _, ok := researchField(q.X); !ok {
		return out, fault(domain.Invalid, "Unknown analysis field")
	}
	if q.Y != "" {
		if _, ok := researchField(q.Y); !ok {
			return out, fault(domain.Invalid, "Unknown cross field")
		}
	}
	if q.Sort != "asc" && q.Sort != "desc" && q.Sort != "random" && q.Sort != "typical" {
		return out, fault(domain.Invalid, "Invalid research sort")
	}
	gear, err := s.Gear(ctx, actor)
	if err != nil {
		return out, err
	}
	allowed := cameras(gear)
	need := map[string]bool{q.X: true, q.Y: true}
	if q.PortraitSummary {
		if q.X != "portraitLayout" {
			return out, fault(domain.Invalid, "Invalid portrait summary")
		}
		need["focal"] = true
		out.Covers = map[string]ports.FramingKey{}
	}
	ranks := map[string]uint64{}
	summary := portraitSummary{out.Facets, out.Covers, ranks}
	hasShot := slices.ContainsFunc(q.Filters, func(f ports.ResearchFilter) bool { return f.Field == "shot" })
	var baseFilters []ports.ResearchFilter
	for _, f := range q.Filters {
		if f.Field != "lens" && f.Field != "focalRange" && f.Field != "eqRange" && f.Field != "focal" {
			baseFilters = append(baseFilters, f)
		}
	}
	for _, f := range append(slices.Clone(q.Filters), q.Selection...) {
		if f.Field == "focalRange" || f.Field == "eqRange" {
			if _, _, ok := zoomBounds(f.Bucket); !ok || len(f.Bucket) > 64 {
				return out, fault(domain.Invalid, "Invalid focal range")
			}
			need["focal"] = true
			continue
		}
		if f.Field == "portraitZone" && len(f.Bucket) > 0 && len(f.Bucket) < 20 {
			need["portraitLayout"] = true
			continue
		}
		if f.Field == "coverage" && validCell(f.Bucket) {
			need["coverage"] = true
			continue
		}
		if _, ok := researchField(f.Field); !ok || len(f.Bucket) > 256 || f.Bucket == "" {
			return out, fault(domain.Invalid, "Invalid research filter")
		}
		need[f.Field] = true
	}
	if len(allowed) == 0 {
		return out, nil
	}
	source, ok := s.assets.(ports.ResearchAssets)
	if !ok {
		return out, fault(domain.Unavailable, "Research source unavailable")
	}
	index, ok := s.index.(ports.ResearchIndex)
	if !ok {
		return out, fault(domain.Unavailable, "Research index unavailable")
	}
	scenic := need["portraitLayout"] || need["portraitPattern"] || need["portraitLesson"] || need["shot"] || need["topic"]
	outlines := need["placement"] || need["coverage"] || need["outlineLine"] || need["outlineCross"] || need["marginLeft"] || need["marginRight"] || need["marginTop"] || need["marginBottom"]
	for _, key := range thirdFields {
		outlines = outlines || need[key]
	}
	enriched := outlines
	for id := range need {
		f, _ := researchField(id)
		if f.Source == "framing" || f.Source == "review" {
			enriched = true
		}
	}
	// 画像索引覆盖主构图样片。任意交叉字段仍需走通用报表逻辑。
	revision := ""
	if r, ok := index.(interface{ ResearchRevision() string }); ok {
		revision = r.ResearchRevision()
	}
	scope := allowed.scope()
	var portraits map[string]ports.PortraitFeature
	indexed := s.portraits != nil && portraitQuery(q, need)
	if indexed {
		portraits, err = s.portraits(actor.User.ID)
		if err != nil {
			return out, err
		}
		scope.IDs = make([]string, 0, len(portraits))
		for id, p := range portraits {
			if portraitMatches(p, q.Filters) {
				scope.IDs = append(scope.IDs, id)
			}
		}
		if len(scope.IDs) == 0 {
			return out, nil
		}
	} else {
		select {
		case researchSlot <- struct{}{}:
			defer func() { <-researchSlot }()
		default:
			return out, fault(domain.Unavailable, "Photography query busy")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	start := time.Now()
	// 每批重开只读快照；若发布/人工反馈发生变化，拒绝混合代次的统计。
	var reader ports.ResearchReader
	if enriched && (!indexed || q.Evidence) {
		var err error
		reader, err = index.OpenResearch(ctx)
		if err != nil {
			return out, fault(domain.Unavailable, "Photography index unavailable")
		}
		defer reader.Close()
	}
	distances := map[string]float64{}
	photos := make([]ports.ResearchSample, 0, 1024)
	counts := map[[2]string]int{}
	scanned := 0
	requested := make([]string, 0, len(need))
	for id := range need {
		requested = append(requested, id)
	}
	err = source.ScanResearch(ctx, actor.User.ID, scope, requested, q.From, q.To, func(batch []ports.ResearchPhoto) error {
		scanned += len(batch)
		if scanned > 500000 {
			return fault(domain.Unavailable, "Research library limit exceeded")
		}
		keys := []ports.FramingKey{}
		for _, p := range batch {
			if allowed.accepts(p) {
				keys = append(keys, ports.FramingKey{ID: p.ID, Version: p.Version})
			}
		}
		var extra map[string]ports.ResearchEnrichment
		if enriched && !indexed {
			var err error
			extra, err = readResearchBatch(ctx, reader, actor.User.ID, keys, outlines || scenic)
			if err != nil {
				return err
			}
		}
		for _, p := range batch {
			if !allowed.accepts(p) {
				continue
			}
			v := p.Values
			for _, id := range []string{"focal", "aperture", "iso", "temperature"} {
				if n, ok := researchNumber(v[id]); !ok || n <= 0 {
					delete(v, id)
				}
			}
			if domain.HasCaptureExposure("1", p.Shutter) {
				v["shutter"] = researchShutter(p.Shutter)
			}
			e := extra[p.ID]
			var guide *ports.PortraitGuide
			if indexed {
				f, ok := portraits[p.ID]
				if !ok || f.Version != p.Version {
					continue
				}
				v["topic"] = f.Topic

				for i, key := range thirdFields {
					if f.Thirds[i] != "" {
						v[key] = f.Thirds[i]
					}
				}
				if f.Placement != "" {
					v["placement"] = f.Placement
				}
				if f.Shot != "" {
					v["shot"] = f.Shot
				}
				guide = requestedGuide(f.Guide, q.Filters)
				if f.Scene != "" {
					v["scene"] = f.Scene
				}
			} else {
				researchEnrich(v, e)
				g := portraitGuide(v, e)
				guide = requestedGuide(g, q.Filters)
			}
			selectGuide(v, guide, q.Filters)
			if need["focal"] {
				zoomValues(v, allowed)
			}
			if guide != nil && need["portraitLayout"] {
				v["portraitZone"] = guide.Zones()
			}
			if q.PortraitSummary && guide != nil && researchMatches(v, baseFilters, true) {
				lens, _ := v["lens"].(string)
				summary.add("portraitLens", lens, p)
				if !slices.ContainsFunc(q.Filters, func(f ports.ResearchFilter) bool { return f.Field == "lens" && f.Bucket != lens }) {
					for _, field := range []string{"focalRange", "eqRange"} {
						if n, ok := researchNumber(v[field]); ok {
							summary.add(field, strconv.FormatFloat(n, 'f', -1, 64), p)
						}
					}
				}
			}
			if outlines && !indexed {
				field := q.X
				if need["coverage"] {
					field = "coverage"
				}
				outlineMetrics(v, e, field, nil)
			}
			if !researchMatches(v, q.Filters, true) {
				continue
			}
			// 封面与组内随机分页共用排序，切换详情时保持同一张照片。
			if q.Sort == "random" {
				b := sha256.Sum256([]byte(q.Seed + ":" + p.ID))
				ranks[p.ID] = binary.BigEndian.Uint64(b[:8])
			}
			if q.PortraitSummary && guide != nil {
				summary.collect(guide, p)
				if guide.Scenic != nil && !hasShot {
					summary.add("portraitLayout", guide.Scenic.Layout, p)
				}
			}
			out.Total++
			for _, id := range []string{"camera", "lens", "year", "rating", "topic"} {
				b := researchBucket(id, v[id])
				if out.Facets[id] == nil {
					out.Facets[id] = map[string]int{}
				}
				if len(out.Facets[id]) < 512 || out.Facets[id][b] > 0 {
					out.Facets[id][b]++
				}
			}

			x := researchBucket(q.X, v[q.X])
			y := ""
			if q.Y != "" {
				y = researchBucket(q.Y, v[q.Y])
			}
			if x == researchMissing {
				out.MissingX++
			}
			if y == researchMissing {
				out.MissingY++
			}
			if x != researchMissing && y != researchMissing {
				out.Valid++
			}
			counts[[2]string{x, y}]++
			if len(counts) > 16384 {
				return fault(domain.Unavailable, "Too many research categories; narrow filters")
			}
			if researchMatches(v, q.Selection, false) {
				scene := ""
				if indexed {
					scene = portraits[p.ID].Scene
				} else if e.Review != nil {
					scene = e.Review.Scene
				}
				if indexed && q.Sort == "typical" && q.X == "portraitLayout" {
					g := requestedGuide(portraits[p.ID].Guide, q.Filters)
					if g != nil && g.Point && len(g.Patterns) > 0 && (g.Patterns[0] == "pointExact" || g.Patterns[0] == "pointNatural") {
						distances[p.ID] = math.Max(math.Abs(g.Target.X-g.Reference.X), math.Abs(g.Target.Y-g.Reference.Y))
					}
				}
				photos = append(photos, ports.ResearchSample{ID: p.ID, Version: p.Version, Scene: scene, X: v[q.X], Y: v[q.Y]})
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return out, err
	}
	if r, ok := index.(interface{ ResearchRevision() string }); enriched && ok && revision != r.ResearchRevision() {
		return out, fault(domain.Conflict, "Photography snapshot changed; retry")
	}
	latest, err := s.Gear(ctx, actor)
	if err != nil {
		return out, err
	}
	if latest.Revision != gear.Revision {
		return out, fault(domain.Conflict, "Camera settings changed; reload")
	}
	out.Matched = len(photos)
	middle := 0.0
	if q.Sort == "typical" {
		nums := []float64{}
		for _, p := range photos {
			if n, ok := researchNumber(p.X); ok {
				nums = append(nums, n)
			}
		}
		slices.Sort(nums)
		if len(nums) > 0 {
			middle = nums[len(nums)/2]
			if len(nums)%2 == 0 {
				middle = (middle + nums[len(nums)/2-1]) / 2
			}
		}
	}
	categoryCounts := map[string]int{}
	for _, p := range photos {
		categoryCounts[researchBucket(q.X, p.X)]++
	}

	slices.SortFunc(photos, func(a, b ports.ResearchSample) int {
		if q.Sort == "random" {
			ah, bh := ranks[a.ID], ranks[b.ID]
			if ah < bh {
				return -1
			}
			if ah > bh {
				return 1
			}
		}
		ax, bx := researchBucket(q.X, a.X), researchBucket(q.X, b.X)
		if ax == researchMissing && bx != researchMissing {
			return 1
		}
		if bx == researchMissing && ax != researchMissing {
			return -1
		}
		an, aok := researchNumber(a.X)
		bn, bok := researchNumber(b.X)
		c := strings.Compare(ax, bx)
		if ax == bx && len(distances) > 0 {
			if distances[a.ID] < distances[b.ID] {
				return -1
			}
			if distances[a.ID] > distances[b.ID] {
				return 1
			}
		}
		if q.Sort == "typical" && !(aok && bok) {
			if categoryCounts[ax] > categoryCounts[bx] {
				c = -1
			} else if categoryCounts[ax] < categoryCounts[bx] {
				c = 1
			}
		}
		if aok && bok {
			if q.Sort == "typical" {
				an = math.Abs(an - middle)
				bn = math.Abs(bn - middle)
			}
			c = 0
			if an < bn {
				c = -1
			}
			if an > bn {
				c = 1
			}
		}
		if q.Sort == "desc" {
			c = -c
		}
		if c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	if q.Offset < len(photos) {
		end := min(q.Offset+q.Limit, len(photos))
		out.Photos = photos[q.Offset:end]
		if q.Evidence && enriched {
			keys := make([]ports.FramingKey, len(out.Photos))
			for i, p := range out.Photos {
				keys[i] = ports.FramingKey{ID: p.ID, Version: p.Version}
			}
			extra, err := readResearchBatch(ctx, reader, actor.User.ID, keys, outlines)
			if err != nil {
				return out, err
			}
			for i, p := range out.Photos {
				proof := &ports.PhotoEvidence{}
				enrichWithEvidence(map[string]any{}, extra[p.ID], proof)
				if !indexed && guideField(q.X) {
					values := map[string]any{}
					researchEnrich(values, extra[p.ID])
					proof.Portrait = requestedGuide(portraitGuide(values, extra[p.ID]), q.Filters)
				} else if indexed && guideField(q.X) {
					proof.Portrait = requestedGuide(portraits[p.ID].Guide, q.Filters)
					proof.Outlines = selectedOutlines(extra[p.ID])
				} else if indexed && q.X == "placement" {
					proof.Outlines = selectedOutlines(extra[p.ID])
					proof.Guide = portraits[p.ID].Axis
				} else if outlines {
					outlineMetrics(map[string]any{}, extra[p.ID], q.X, proof)
				}
				out.Photos[i].Evidence = proof
			}
			if r, ok := index.(interface{ ResearchRevision() string }); ok && revision != r.ResearchRevision() {
				return out, fault(domain.Conflict, "Photography snapshot changed; retry")
			}
		}
		if end < len(photos) {
			out.NextOffset = &end
		}
	}
	for k, n := range counts {
		out.Cells = append(out.Cells, ports.ResearchCell{X: k[0], Y: k[1], Count: n})
	}
	slices.SortFunc(out.Cells, func(a, b ports.ResearchCell) int {
		return strings.Compare(fmt.Sprintf("%s\x00%s", a.X, a.Y), fmt.Sprintf("%s\x00%s", b.X, b.Y))
	})
	out.ElapsedMS = time.Since(start).Milliseconds()
	return out, nil
}
func (s *Framing) Preference(ctx context.Context, actor domain.Actor, p ports.BlindPreference) error {
	if err := framingAccess(actor); err != nil {
		return err
	}
	p.A.ID = strings.ToLower(p.A.ID)
	p.B.ID = strings.ToLower(p.B.ID)
	p.Winner = strings.ToLower(p.Winner)
	if !domain.ValidSceneUUID(p.A.ID) || !domain.ValidSceneUUID(p.B.ID) || p.A.ID == p.B.ID || p.A.Version == "" || p.B.Version == "" || (p.Winner != "" && p.Winner != p.A.ID && p.Winner != p.B.ID) {
		return fault(domain.Invalid, "Invalid blind preference")
	}
	current, err := s.assets.FramingVersions(ctx, actor.User.ID, []string{p.A.ID, p.B.ID})
	if err != nil {
		return err
	}
	if current[p.A.ID] != p.A.Version || current[p.B.ID] != p.B.Version {
		return fault(domain.Conflict, "Photo version changed")
	}
	index, ok := s.index.(ports.ResearchIndex)
	if !ok {
		return fault(domain.Unavailable, "Preference store unavailable")
	}
	return index.SavePreference(ctx, actor.User.ID, p)
}
func (s *Framing) ResearchScene(ctx context.Context, actor domain.Actor, id string) ([]ports.ReviewEntry, error) {
	if err := framingAccess(actor); err != nil {
		return nil, err
	}
	if !domain.ValidSceneUUID(id) {
		return nil, fault(domain.Invalid, "Invalid photo ID")
	}
	id = strings.ToLower(id)
	versions, err := s.assets.FramingVersions(ctx, actor.User.ID, []string{id})
	if err != nil {
		return nil, err
	}
	if versions[id] == "" {
		return nil, fault(domain.Missing, "Photo not found")
	}
	index, ok := s.index.(ports.ResearchIndex)
	if !ok {
		return nil, fault(domain.Unavailable, "Scene index unavailable")
	}
	rows, err := index.ResearchScene(ctx, actor.User.ID, id, versions[id])
	if err != nil {
		return nil, err
	}
	visible, _, err := visibleFraming(ctx, s.assets, actor.User.ID, rows, 0, 100, func(i int) (string, string) { return rows[i].ID, rows[i].Version })
	if err != nil {
		return nil, err
	}
	gear, err := s.Gear(ctx, actor)
	if err != nil {
		return nil, err
	}
	allowed := cameras(gear)
	if len(allowed) == 0 {
		return []ports.ReviewEntry{}, nil
	}
	source, ok := s.assets.(ports.ResearchAssets)
	if !ok {
		return nil, fault(domain.Unavailable, "Photography unavailable")
	}
	scope := allowed.scope()
	scope.IDs = []string{id}
	for _, item := range visible {
		scope.IDs = append(scope.IDs, item.ID)
	}
	matches := map[string]string{}
	err = source.ScanResearch(ctx, actor.User.ID, scope, nil, "", "", func(batch []ports.ResearchPhoto) error {
		for _, p := range batch {
			if allowed.accepts(p) {
				matches[p.ID] = p.Version
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	latest, err := s.Gear(ctx, actor)
	if err != nil {
		return nil, err
	}
	if gear.Revision != latest.Revision || matches[id] != versions[id] {
		return []ports.ReviewEntry{}, nil
	}
	return slices.DeleteFunc(visible, func(row ports.ReviewEntry) bool { return matches[row.ID] != row.Version }), nil
}
