package application

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// GeoFill 的批量修改只涉及图库，写回原片需要单独的、带确认批次的请求。
type GeoFill struct {
	store   ports.GeoFillStore
	geodata *Geodata
}

func NewGeoFill(store ports.GeoFillStore, geodata *Geodata) *GeoFill {
	return &GeoFill{store: store, geodata: geodata}
}

func (s *GeoFill) List(ctx context.Context, actor domain.Actor, q ports.GeoFillQuery) (ports.GeoFillPage, error) {
	if len(q.Cursor) > 256 || len(q.Camera) > 1024 || strings.ContainsRune(q.Camera, 0) ||
		(q.AlbumID != "" && !domain.ValidSceneUUID(q.AlbumID)) || q.Year < 0 || q.Year > 9999 {
		return ports.GeoFillPage{}, fault(domain.Invalid, "Invalid photo filter")
	}
	switch q.Mode {
	case "missing", "filled":
		if !q.From.IsZero() || !q.Until.IsZero() {
			return ports.GeoFillPage{}, fault(domain.Invalid, "Unexpected reference window")
		}
	case "references":
		// 允许跨夏令时边界的三个自然日，禁止把参考点接口变成无界全库查询。
		if q.From.IsZero() || !q.From.Before(q.Until) || q.Until.Sub(q.From) > 76*time.Hour ||
			q.Camera != "" || q.AlbumID != "" || q.Year != 0 {
			return ports.GeoFillPage{}, fault(domain.Invalid, "Invalid reference window")
		}
	default:
		return ports.GeoFillPage{}, fault(domain.Invalid, "Invalid location mode")
	}
	return s.store.GeoFillList(ctx, actor.User.ID, q)
}

func (s *GeoFill) Options(ctx context.Context, actor domain.Actor) (ports.GeoFillOptions, error) {
	return s.store.GeoFillOptions(ctx, actor.User.ID)
}

// Heat 不提供范围时只返回常拍地点。南北、东西边界必须围出非空区域。
func (s *GeoFill) Heat(ctx context.Context, actor domain.Actor, b *ports.GeoHeatBounds) ([]ports.GeoHeatPoint, error) {
	if b != nil {
		if !(math.Abs(b.West) <= 180 && math.Abs(b.East) <= 180 && b.South >= -90 && b.North <= 90 &&
			b.South < b.North && b.West != b.East && !(b.West == 180 && b.East == -180)) {
			return nil, fault(domain.Invalid, "Invalid heat map bounds")
		}
	}
	return s.store.GeoFillHeat(ctx, actor.User.ID, b)
}

func geoFillBatch(ids []string) error {
	if len(ids) == 0 || len(ids) > 200 {
		return fault(domain.Invalid, "Select 1 to 200 photos")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !domain.ValidSceneUUID(id) || seen[strings.ToLower(id)] {
			return fault(domain.Invalid, "Invalid photo selection")
		}
		seen[strings.ToLower(id)] = true
	}
	return nil
}

func (s *GeoFill) Confirm(ctx context.Context, actor domain.Actor, ids []string, lat, lon float64) (string, error) {
	if err := geoFillBatch(ids); err != nil {
		return "", err
	}
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 || (lat == 0 && lon == 0) {
		return "", fault(domain.Invalid, "Invalid coordinates")
	}
	locations, err := s.geodata.Reverse(ctx, lat, lon)
	if err != nil {
		return "", err
	}
	batch := domain.NewFutoUUID()
	if err = s.store.ConfirmGeoFill(ctx, actor.User.ID, batch, ids, lat, lon, locations[0]); err != nil {
		return "", err
	}
	return batch, nil
}

func (s *GeoFill) Undo(ctx context.Context, actor domain.Actor, batch string, ids []string) error {
	if err := geoFillBatch(ids); err != nil {
		return err
	}
	if !domain.ValidSceneUUID(batch) {
		return fault(domain.Invalid, "Invalid location batch")
	}
	return s.store.UndoGeoFill(ctx, actor.User.ID, batch, ids)
}
