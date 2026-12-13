package postgres

import (
	"bytes"
	"context"
	"crypto/sha1"
	"image"
	"image/jpeg"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

func TestTimelineGroup(t *testing.T) {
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
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TEMP TABLE asset(id uuid PRIMARY KEY,"backupSourceId" uuid,"originalPath" text DEFAULT 'source',"backupMetadata" bytea,"backupChecksum" bytea,"contentChecksum" bytea,"checksumAlgorithm" text DEFAULT 'sha1-path',"isExternal" boolean DEFAULT true,type text DEFAULT 'IMAGE',"ownerId" int DEFAULT 1,"libraryId" int DEFAULT 1,"deletedAt" timestamptz,"isOffline" boolean DEFAULT false,"localDateTime" timestamptz DEFAULT '2000-01-01T00:00:00Z');
 CREATE TEMP TABLE fork_iphone_upload_origin("assetId" uuid);
 CREATE TEMP TABLE fork_asset_version("assetId" uuid,current boolean);
 CREATE TEMP TABLE asset_metadata("assetId" uuid,key text,value jsonb);
 CREATE TEMP TABLE fork_iphone_source_snapshot("sourceId" uuid,checksum bytea,path text);
 CREATE TEMP TABLE asset_exif("assetId" uuid,"dateTimeOriginal" timestamptz);
 CREATE TEMP TABLE fork_asset_task_status("assetId" uuid,"taskName" text,status text,"errorMessage" text);`)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 10, 10)), nil); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	recipe, err := domain.CreateBackupSelfRecovery(data)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha1.Sum(data)
	a := ports.WorkerTimelineAsset{ID: "10000000-0000-0000-0000-000000000000", OriginalPath: "source", ContentChecksum: digest[:]}
	exec(`INSERT INTO asset(id,"contentChecksum") VALUES($1,$2)`, a.ID, digest[:])
	exec(`INSERT INTO asset(id,"backupSourceId","contentChecksum","backupChecksum","backupMetadata") SELECT md5(i::text)::uuid,$1,$2,$2,$3 FROM generate_series(1,2) i`, a.ID, digest[:], recipe)
	exec(`INSERT INTO fork_iphone_source_snapshot SELECT id,"contentChecksum",'snapshot' FROM asset WHERE "backupSourceId" IS NULL;
 INSERT INTO asset_exif SELECT id,"localDateTime" FROM asset;
 INSERT INTO fork_asset_task_status SELECT id,'timeline-date-freeze','skipped','TIMELINE_EXIF_PROTECTED' FROM asset`)
	store := WorkerTimelineStore{ReadSnapshot: func(context.Context, string, string, []byte) ([]byte, error) { return data, nil }}
	date := ports.WorkerTimelineDate{"instant": "2000-01-01T00:00:00Z", "timeZone": "UTC"}
	check := func(block bool) {
		t.Helper()
		for _, lock := range []bool{false, true} {
			group, protected, err := store.timelineGroup(ctx, tx, a, date, lock)
			if err != nil || protected != block || (!block && len(group) != 2) || block && len(group) != 0 {
				t.Fatalf("lock=%v protected=%v refs=%d err=%v", lock, protected, len(group), err)
			}
		}
	}
	check(false)
	exec(`UPDATE fork_asset_task_status SET status='completed',"errorMessage"='TIMELINE_DISPLAY_DATE/TIMELINE_EXIF_PROTECTED' WHERE "assetId"=md5('2')::uuid`)
	check(false)
	for _, q := range []string{
		`UPDATE fork_asset_task_status SET "errorMessage"='TIMELINE_DISPLAY_DATE/TIMELINE_METADATA_WARNING' WHERE "assetId"=md5('2')::uuid`,
		`UPDATE asset_exif SET "dateTimeOriginal"="dateTimeOriginal"+interval '1 second' WHERE "assetId"=md5('2')::uuid`,
		`UPDATE asset SET "localDateTime"=now() WHERE id=md5('2')::uuid`,
		`UPDATE asset SET "backupChecksum"=decode(repeat('00',20),'hex') WHERE id=md5('2')::uuid`,
		`UPDATE asset SET "backupMetadata"='broken' WHERE id=md5('2')::uuid`,
		`INSERT INTO asset(id) VALUES(gen_random_uuid())`,
		`INSERT INTO asset_metadata SELECT id,'mobile-app','{"createdAt":"2000-01-01T08:00:00Z"}' FROM asset`,
		`DELETE FROM fork_iphone_source_snapshot`,
		`UPDATE fork_asset_task_status SET status='running'`,
		`INSERT INTO fork_iphone_upload_origin SELECT id FROM asset`,
	} {
		exec("SAVEPOINT changed")
		exec(q)
		check(true)
		exec("ROLLBACK TO changed")
	}
	check(false)
}
