package application

import (
	"github.com/mental1104/immich/server/internal/domain"
	"testing"
)

func TestAggregateValidation(t *testing.T) {
	q := domain.AggregateQuery{GroupBy: []string{"year", "model", "type"}, Metrics: []string{"count", "distinctDays"}, Timezone: "Asia/Shanghai", Limit: 500, Scope: "owner", Deduplication: "original"}
	if !validAggregate(q) {
		t.Fatal("valid dimensions rejected")
	}
	for _, mutate := range []func(*domain.AggregateQuery){
		func(q *domain.AggregateQuery) { q.GroupBy = []string{"originalPath"} },
		func(q *domain.AggregateQuery) { q.Metrics = []string{"count(*)"} },
		func(q *domain.AggregateQuery) { q.Timezone = "../private" },
		func(q *domain.AggregateQuery) { q.Scope = "locked" },
		func(q *domain.AggregateQuery) { q.Limit = 1001 },
		func(q *domain.AggregateQuery) {
			q.GroupBy = []string{"iso"}
			q.BucketBy = "iso"
			q.Boundaries = []float64{200, 100}
		},
	} {
		bad := q
		mutate(&bad)
		if validAggregate(bad) {
			t.Fatal(bad)
		}
	}
}
