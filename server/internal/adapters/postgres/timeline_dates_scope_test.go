package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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
 CREATE TEMP TABLE asset_job_status("assetId" uuid PRIMARY KEY,"metadataExtractedAt" timestamptz);
 CREATE TEMP TABLE asset(id uuid PRIMARY KEY,type text,visibility text DEFAULT 'timeline',"deletedAt" timestamptz,"isOffline" boolean,"contentChecksum" bytea,"backupSourceId" uuid,"ownerId" uuid,"libraryId" uuid,"originalPath" text,"localDateTime" timestamptz,"fileCreatedAt" timestamptz,"backupChecksum" bytea,"backupMetadata" bytea);
 CREATE TEMP TABLE fork_iphone_source_snapshot("sourceId" uuid,checksum bytea);
 CREATE TEMP TABLE asset_exif("assetId" uuid PRIMARY KEY,"dateTimeOriginal" timestamptz,"timeZone" text);
 CREATE TEMP TABLE asset_metadata("assetId" uuid,key text,value jsonb);
 CREATE TEMP TABLE fork_asset_task_status("assetId" uuid,"taskName" text,status text,"errorMessage" text,"completedAt" timestamptz,"updatedAt" timestamptz,"failedAt" timestamptz);
 INSERT INTO asset(id,type,"deletedAt","isOffline") SELECT md5(i::text)::uuid,CASE WHEN i=4 THEN 'VIDEO' ELSE 'IMAGE' END,CASE WHEN i=2 THEN now() END,i=3 FROM generate_series(1,4) i;
 INSERT INTO asset(id,type,"deletedAt","isOffline") VALUES (md5('5')::uuid,'VIDEO',now(),false),(md5('6')::uuid,'VIDEO',NULL,true),(md5('7')::uuid,'VIDEO',NULL,false);
 INSERT INTO asset(id,type,visibility,"isOffline") VALUES(md5('8')::uuid,'VIDEO','hidden',false);
 INSERT INTO asset_exif SELECT id,now() FROM asset WHERE id<>md5('7')::uuid;
 INSERT INTO asset_metadata("assetId",key) SELECT id,'fork.timeline-date-freeze' FROM asset;
 INSERT INTO fork_asset_task_status("assetId","taskName",status) SELECT id,'timeline-date-freeze','failed' FROM asset;`)
	if err != nil {
		t.Fatal(err)
	}
	q := sqlcgen.New(conn)
	for _, want := range []int32{1, 2} {
		row, err := q.TimelineDateTotals(ctx)
		if err != nil || row.HiddenVideos != 1 || row.Videos != want+1 || row.VideoDates != want || row.Total != 2*want+1 || row.Failed != row.Total || row.Frozen != row.Total || row.VideoProcessed != want+1 || row.VideoFailed != want+1 {
			t.Fatal(row, err)
		}
		ids, err := q.FailedTimelineDates(ctx)
		if err != nil || len(ids) != int(2*want+1) {
			t.Fatal(ids, err)
		}
		if _, err = conn.Exec(ctx, `UPDATE asset SET "deletedAt"=NULL WHERE "deletedAt" IS NOT NULL`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = conn.Exec(ctx, `UPDATE fork_asset_task_status SET status='skipped';
 UPDATE fork_asset_task_status SET status='completed',"errorMessage"='TIMELINE_VIDEO_USER_CONFIRMED' WHERE "assetId"=md5('5')::uuid;
 UPDATE fork_asset_task_status SET "errorMessage"='TIMELINE_VIDEO_PRESENT' WHERE "assetId"=md5('7')::uuid;
 UPDATE fork_asset_task_status SET "errorMessage"='TIMELINE_VIDEO_MISSING' WHERE "assetId"=md5('4')::uuid;
 UPDATE fork_asset_task_status SET "errorMessage"='TIMELINE_EXIF_PRESENT' WHERE "assetId"=md5('1')::uuid;`); err != nil {
		t.Fatal(err)
	}
	row, err := q.TimelineDateTotals(ctx)
	if err != nil || row.Skipped != 4 || row.VideoConfirmed != 1 || row.Completed != 1 || row.VideoExisting != 1 || row.VideoMissing != 1 || row.Existing != 1 || row.Written != 0 {
		t.Fatal(row, err)
	}
	// 共享证明一旦与当前恢复配方不符，就不能再显示完成。
	if _, err = conn.Exec(ctx, `
 UPDATE asset SET "ownerId"=md5('o')::uuid,"libraryId"=md5('l')::uuid,"originalPath"='sample',"localDateTime"=now(),"contentChecksum"='sample';
 UPDATE asset_exif SET "dateTimeOriginal"=now();
 UPDATE asset SET "backupSourceId"=md5('1')::uuid,"backupChecksum"='original',"backupMetadata"='recipe' WHERE id=md5('2')::uuid;
 INSERT INTO fork_iphone_source_snapshot VALUES(md5('1')::uuid,'sample');
 UPDATE fork_asset_task_status SET "errorMessage"='TIMELINE_SHARED_DATE' WHERE "assetId"=md5('2')::uuid;
 UPDATE asset_metadata SET value=jsonb_build_object('phase','locked','verifiedShared',jsonb_build_object('checksum',encode('sample'::bytea,'hex'),'members',jsonb_build_object(md5('2')::uuid::text,encode('original'::bytea,'hex')||':'||encode(sha256('recipe'::bytea),'hex')))) WHERE "assetId"=md5('1')::uuid;`); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int32{1, 0} {
		row, err = q.TimelineDateTotals(ctx)
		if err != nil || row.Linked != want {
			t.Fatal(row, err)
		}
		if _, err = conn.Exec(ctx, `UPDATE asset SET "backupMetadata"='changed' WHERE id=md5('2')::uuid`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = conn.Exec(ctx, `UPDATE fork_asset_task_status SET status='running' WHERE "assetId"=md5('1')::uuid; UPDATE asset_exif SET "timeZone"='+08:00'; UPDATE asset SET "localDateTime"=e."dateTimeOriginal"+interval '8h' FROM asset_exif e WHERE e."assetId"=id`); err != nil {
		t.Fatal(err)
	}
	n, err := q.FinishTimelineDatabaseDate(ctx, "c4ca4238-a0b9-2382-0dcc-509a6f75849b")
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err = conn.Exec(ctx, `UPDATE fork_asset_task_status SET status='running' WHERE "assetId"=md5('4')::uuid`); err != nil {
		t.Fatal(err)
	}
	var video string
	if err = conn.QueryRow(ctx, `SELECT md5('4')::uuid::text`).Scan(&video); err != nil {
		t.Fatal(err)
	}
	if n, err = q.FinishTimelineDatabaseDate(ctx, video); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if _, err = conn.Exec(ctx, `UPDATE asset SET "fileCreatedAt"=e."dateTimeOriginal" FROM asset_exif e WHERE e."assetId"=id AND id=md5('4')::uuid`); err != nil {
		t.Fatal(err)
	}
	if n, err = q.FinishTimelineDatabaseDate(ctx, video); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	for _, want := range []int32{1, 0} {
		row, err = q.TimelineDateTotals(ctx)
		if err != nil || row.VideoDatabaseOnly != want || row.VideoExisting != 1 || row.VideoMissing != 0 || row.DatabaseOnly != want {
			t.Fatal(row, err)
		}
		if _, err = conn.Exec(ctx, `UPDATE asset_exif SET "dateTimeOriginal"=NULL`); err != nil {
			t.Fatal(err)
		}
	}
	// 展示时间与拍摄时区可能有分歧。必须有日期，且不可覆盖未决发布。
	if _, err = conn.Exec(ctx, `UPDATE asset_exif SET "dateTimeOriginal"=now();
 UPDATE fork_asset_task_status SET status='running' WHERE "assetId"=md5('1')::uuid;
 UPDATE asset SET "localDateTime"=now() WHERE id=md5('1')::uuid`); err != nil {
		t.Fatal(err)
	}
	arg := sqlcgen.FinishTimelineDisplayDateParams{AssetID: "c4ca4238-a0b9-2382-0dcc-509a6f75849b", Reason: "TIMELINE_PROCESSING_FAILED"}
	if n, err = q.FinishTimelineDisplayDate(ctx, arg); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	arg.Reason = "TIMELINE_EXIF_PROTECTED"
	for _, phase := range []string{"prepared", "embedded", "locked"} {
		if _, err = conn.Exec(ctx, `UPDATE asset_metadata SET value=jsonb_build_object('phase',$1::text) WHERE "assetId"=md5('1')::uuid`, phase); err != nil {
			t.Fatal(err)
		}
		if n, err = q.FinishTimelineDisplayDate(ctx, arg); err != nil || (n == 1) != (phase == "locked") {
			t.Fatal(phase, n, err)
		}
	}
	for _, want := range []int32{1, 0} {
		row, err = q.TimelineDateTotals(ctx)
		if err != nil || row.DatabaseOnly != want || row.Written != 0 {
			t.Fatal(row, err)
		}
		if _, err = conn.Exec(ctx, `UPDATE asset_exif SET "dateTimeOriginal"=NULL`); err != nil {
			t.Fatal(err)
		}
	}
	// 先跳过、后提取。未就绪、真实失败、其他跳过和未决写入不得被复核覆盖。
	arg.Recheck = true
	for _, tc := range []struct {
		sql  string
		want int64
	}{
		{`UPDATE fork_asset_task_status SET status='skipped',"errorMessage"='TIMELINE_EXIF_PROTECTED' WHERE "assetId"=md5('1')::uuid; UPDATE asset_exif SET "dateTimeOriginal"=now()`, 0},
		{`INSERT INTO asset_job_status VALUES (md5('1')::uuid,now()); UPDATE asset_exif SET "dateTimeOriginal"=NULL`, 0},
		{`UPDATE asset_exif SET "dateTimeOriginal"=now(); UPDATE fork_asset_task_status SET status='failed'`, 0},
		{`UPDATE fork_asset_task_status SET status='running'`, 0},
		{`UPDATE fork_asset_task_status SET status='skipped',"errorMessage"='TIMELINE_SHARED_DATE'`, 0},
		{`UPDATE fork_asset_task_status SET "errorMessage"='TIMELINE_EXIF_PROTECTED'; UPDATE asset_metadata SET value='{"phase":"locked","plan":{}}'`, 0},
		{`DELETE FROM asset_metadata; UPDATE asset SET "isOffline"=true`, 0},
		{`UPDATE asset SET "isOffline"=false WHERE id=md5('1')::uuid`, 1},
		{`SELECT 1`, 0},
	} {
		if _, err := conn.Exec(ctx, tc.sql); err != nil {
			t.Fatal(err)
		}
		if n, err := q.FinishTimelineDisplayDate(ctx, arg); err != nil || n != tc.want {
			t.Fatal(tc.sql, n, err)
		}
	}
	if row, err := q.TimelineDateTotals(ctx); err != nil || row.DatabaseOnly != 1 || row.Written != 0 {
		t.Fatal(row, err)
	}
}

func TestTimelineAuditCAS(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `
 CREATE TEMP TABLE asset(id uuid PRIMARY KEY,type text,"deletedAt" timestamptz,"isOffline" boolean,"originalPath" text,"updatedAt" timestamptz,"backupChecksum" bytea);
 CREATE TEMP TABLE asset_metadata("assetId" uuid,key text,value jsonb);
 CREATE TEMP TABLE fork_asset_task_status("assetId" uuid,"taskName" text,status text,"errorMessage" text,"updatedAt" timestamptz,generation int,"queuedAt" timestamptz,"startedAt" timestamptz,"completedAt" timestamptz);
 INSERT INTO asset SELECT md5(i::text)::uuid,'IMAGE',NULL,false,'/test/'||i,now(),NULL FROM generate_series(1,2) i;
 INSERT INTO fork_asset_task_status SELECT id,'timeline-date-freeze','skipped',NULL,now(),1 FROM asset;`)
	if err != nil {
		t.Fatal(err)
	}
	s := NewWorkerTimelineStore(pool)
	page, err := s.TimelineAuditPage(ctx, "00000000-0000-0000-0000-000000000000")
	if err != nil || len(page) != 2 {
		t.Fatal(len(page), err)
	}
	for i, r := range page {
		stale := r
		stale.Path += ".changed"
		if ok, e := s.RecordTimelineAudit(ctx, stale, true); ok || e != nil {
			t.Fatal(ok, e)
		}
		if ok, e := s.RecordTimelineAudit(ctx, r, i == 0); !ok || e != nil {
			t.Fatal(ok, e)
		}
		if ok, e := s.RecordTimelineAudit(ctx, r, false); ok || e != nil {
			t.Fatal(ok, e)
		}
	}
	var n int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM fork_asset_task_status WHERE (generation=2 AND status='queued') OR (generation=1 AND status='skipped' AND "errorMessage"='TIMELINE_EXIF_PRESENT')`).Scan(&n)
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
}
