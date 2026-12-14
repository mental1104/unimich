package postgres

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// 仅在隔离容器的空数据库中运行，覆盖实际 SQL 和并发事务。
func TestAssetCaptureEdits(t *testing.T) {
	if os.Getenv("UNIMICH_CAPTURE_EDIT_TEST") != "isolated" {
		t.Skip("requires isolated capture_edit_test PostgreSQL")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=capture_edit_test timezone=UTC")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := &MediaStore{pool: pool, q: sqlcgen.New(pool)}
	const owner = "00000000-0000-4000-8000-000000000900"
	var ids []string
	for i := 1; i <= 3; i++ {
		ids = append(ids, fmt.Sprintf("00000000-0000-4000-8000-%012d", i))
	}
	_, err = pool.Exec(ctx, `
CREATE TABLE asset(id uuid PRIMARY KEY, "ownerId" uuid, "fileCreatedAt" timestamptz, "localDateTime" timestamptz,
 duration float8, "fileModifiedAt" timestamptz, width float8, height float8);
CREATE TABLE asset_exif("assetId" uuid PRIMARY KEY,"dateTimeOriginal" timestamptz,"timeZone" varchar,"lockedProperties" varchar[],
 description text, latitude float8, longitude float8, rating int);
INSERT INTO asset SELECT ('00000000-0000-4000-8000-00000000000'||i)::uuid,'00000000-0000-4000-8000-000000000900',
 '2025-01-01T01:15:10.123456Z','2025-01-01T09:15:10.123456Z' FROM generate_series(1,3) i;
INSERT INTO asset_exif("assetId","dateTimeOriginal","timeZone","lockedProperties") SELECT id,
 CASE WHEN right(id::text,1)='1' THEN "fileCreatedAt" END,'UTC+8',ARRAY['fork.geo-fill']
 FROM asset WHERE right(id::text,1)<>'3';`)
	if err != nil {
		t.Fatal(err)
	}
	check := func(id, instant, wall string) {
		t.Helper()
		var file, local, original time.Time
		var locks []string
		err := pool.QueryRow(ctx, `SELECT a."fileCreatedAt",a."localDateTime",e."dateTimeOriginal",e."lockedProperties"
 FROM asset a JOIN asset_exif e ON e."assetId"=a.id WHERE a.id=$1`, id).Scan(&file, &local, &original, &locks)
		if err != nil || !file.Equal(original) || file.UTC().Format(time.RFC3339Nano) != instant || local.UTC().Format(time.RFC3339Nano) != wall ||
			!slices.Contains(locks, "dateTimeOriginal") || !slices.Contains(locks, "timeZone") || id != ids[2] && !slices.Contains(locks, "fork.geo-fill") {
			t.Fatalf("capture mismatch %v %v %v %v %v", file, local, original, locks, err)
		}
	}
	// 两次同时平移，重复 ID 在同一批只计算一次。覆盖跨日、空日期、无 EXIF、原补位锁。
	done := make(chan error, 2)
	for range 2 {
		go func() {
			done <- s.PatchEXIF(ctx, owner, []string{ids[2], ids[1], ids[0], ids[2]}, domain.EXIFPatch{RelativeMinutes: -480}, false)
		}()
	}
	for range 2 {
		if err = <-done; err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range ids {
		check(id, "2024-12-31T09:15:10.123456Z", "2024-12-31T17:15:10.123456Z")
	}
	date, zone := "2025-03-09T01:30:00-05:00", "America/New_York"
	if err = s.PatchEXIF(ctx, owner, ids[:1], domain.EXIFPatch{Date: &date, Zone: &zone}, true); err != nil {
		t.Fatal(err)
	}
	check(ids[0], "2025-03-09T06:30:00Z", "2025-03-09T01:30:00Z")
	if err = s.PatchEXIF(ctx, owner, ids[:1], domain.EXIFPatch{RelativeMinutes: 60}, false); err != nil {
		t.Fatal(err)
	}
	check(ids[0], "2025-03-09T07:30:00Z", "2025-03-09T03:30:00Z")
	zone = "-03:30"
	if err = s.PatchEXIF(ctx, owner, ids[:1], domain.EXIFPatch{Zone: &zone}, false); err != nil {
		t.Fatal(err)
	}
	zone = "Bad/Zone"
	if err = s.PatchEXIF(ctx, owner, ids, domain.EXIFPatch{RelativeMinutes: 120, Zone: &zone}, false); err == nil {
		t.Fatal("accepted invalid time zone")
	}
	// 已开始解析的旧任务不能撤销后续手动时间修改。
	old := time.Unix(0, 0)
	if err = s.q.SaveWorkerMetadataAsset(ctx, sqlcgen.SaveWorkerMetadataAssetParams{ID: ids[0], PreviousCreated: old, PreviousLocal: old, LocalDate: old, OriginalDate: old, Modified: old}); err != nil {
		t.Fatal(err)
	}
	check(ids[0], "2025-03-09T07:30:00Z", "2025-03-09T04:00:00Z")
}
