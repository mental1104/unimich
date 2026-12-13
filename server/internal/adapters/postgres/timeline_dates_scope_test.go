package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
)

func TestTimelineLiveScope(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, `
 CREATE TEMP TABLE asset(id uuid PRIMARY KEY,type text,"deletedAt" timestamptz,"isOffline" boolean);
 CREATE TEMP TABLE asset_metadata("assetId" uuid,key text);
 CREATE TEMP TABLE fork_asset_task_status("assetId" uuid,"taskName" text,status text);
 INSERT INTO asset SELECT md5(i::text)::uuid,CASE WHEN i=4 THEN 'VIDEO' ELSE 'IMAGE' END,CASE WHEN i=2 THEN now() END,i=3 FROM generate_series(1,4) i;
 INSERT INTO asset_metadata SELECT id,'fork.timeline-date-freeze' FROM asset;
 INSERT INTO fork_asset_task_status SELECT id,'timeline-date-freeze','failed' FROM asset;`)
	if err != nil {
		t.Fatal(err)
	}
	q := sqlcgen.New(conn)
	for _, want := range []int32{1, 2} {
		row, err := q.TimelineDateTotals(ctx)
		if err != nil || row.Total != want || row.Failed != want || row.Frozen != want {
			t.Fatal(row, err)
		}
		ids, err := q.FailedTimelineDates(ctx)
		if err != nil || len(ids) != int(want) {
			t.Fatal(ids, err)
		}
		if _, err = conn.Exec(ctx, `UPDATE asset SET "deletedAt"=NULL WHERE "deletedAt" IS NOT NULL`); err != nil {
			t.Fatal(err)
		}
	}
}
