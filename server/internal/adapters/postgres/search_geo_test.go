package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"testing"
)

func TestTravelCircle(t *testing.T) {
	dsn := os.Getenv("UNIMICH_UNIFIED_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("dedicated search database required")
	}
	ctx := context.Background()
	db, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	b := searchSQL{}
	expr, err := b.structuredCondition(domain.SearchCondition{Field: "forkGeo", Operator: "within", Value: domain.SearchValue{Kind: domain.SearchNumbers, Numbers: []float64{0, 179.999, 300}}})
	if err != nil {
		t.Fatal(err)
	}
	var got string
	err = db.QueryRow(ctx, `WITH asset_exif(id,latitude,longitude) AS (VALUES ('a',0::float8,179.999::float8),('b',0,-179.999),('c',0,179.99),('d',null,179.999),('e',0,null)) SELECT string_agg(id,'' ORDER BY id) FROM asset_exif WHERE `+expr, b.args...).Scan(&got)
	if err != nil || got != "ab" {
		t.Fatalf("matches %q: %v", got, err)
	}
}
