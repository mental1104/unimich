package application

import (
	"context"
	"slices"
	"time"
	_ "time/tzdata"

	"github.com/mental1104/immich/server/internal/domain"
)

func (s *Search) Aggregate(ctx context.Context, actor domain.Actor, q domain.AggregateQuery) (domain.AggregateTable, error) {
	if actor.SharedLink != nil || actor.User.ID == "" {
		return domain.AggregateTable{}, fault(domain.Forbidden, "Forbidden")
	}
	if q.Timezone == "" {
		q.Timezone = "Asia/Shanghai"
	}
	if q.Scope == "" {
		q.Scope = "visible"
	}
	if q.Deduplication == "" {
		q.Deduplication = "original"
	}
	if len(q.Metrics) == 0 {
		q.Metrics = []string{"count"}
	}
	if q.Limit == 0 {
		q.Limit = 500
	}
	if !validAggregate(q) {
		return domain.AggregateTable{}, fault(domain.Invalid, "Invalid aggregate parameters")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return s.store.SearchAggregate(ctx, actor.User.ID, q)
}

func validAggregate(q domain.AggregateQuery) bool {
	if len(q.GroupBy) > 4 || len(q.Metrics) > 10 || q.Limit < 1 || q.Limit > 1000 || q.Offset < 0 || q.Offset > 1000000 || len(q.Model) > 120 || len(q.Lens) > 120 || len(q.Extension) > 16 || len(q.Timezone) > 64 || q.Timezone == "Local" {
		return false
	}
	if !slices.Contains([]string{"visible", "owner", "shared"}, q.Scope) || !slices.Contains([]string{"", "IMAGE", "VIDEO"}, q.Type) || !slices.Contains([]string{"original", "rawJpeg", "burst"}, q.Deduplication) {
		return false
	}
	if q.After != nil && q.Before != nil && !q.After.Before(*q.Before) {
		return false
	}
	if _, err := time.LoadLocation(q.Timezone); err != nil {
		return false
	}
	for i, k := range q.GroupBy {
		if slices.Contains(q.GroupBy[:i], k) || !slices.Contains([]string{"year", "month", "day", "make", "model", "lensModel", "extension", "type", "focalLength", "fNumber", "iso", "exposureTime", "city", "country", "rating"}, k) {
			return false
		}
	}
	for i, k := range q.Metrics {
		if slices.Contains(q.Metrics[:i], k) || !slices.Contains([]string{"count", "totalSize", "missingSize", "distinctDays", "favoriteCount", "favoriteRate", "rawJpegPairs", "burstGroups", "captureCount"}, k) {
			return false
		}
	}
	if q.BucketBy == "" {
		return len(q.Boundaries) == 0
	}
	if !slices.Contains(q.GroupBy, q.BucketBy) || !slices.Contains([]string{"focalLength", "fNumber", "iso"}, q.BucketBy) || len(q.Boundaries) < 1 || len(q.Boundaries) > 30 {
		return false
	}
	for i, n := range q.Boundaries {
		if n <= 0 || n > 1e8 || i > 0 && n <= q.Boundaries[i-1] {
			return false
		}
	}
	return true
}
