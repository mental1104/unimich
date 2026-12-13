package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// TestQueueProgressScope 仅在隔离容器运行，用临时表验证同一快照中的覆盖范围与旧账本回退。
func TestQueueProgressScope(t *testing.T) {
	if os.Getenv("UNIMICH_QUEUE_PROGRESS_TEST") != "isolated" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, "host=/var/run/postgresql user=postgres dbname=postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, `
 CREATE TEMP TABLE asset(id int,type text,visibility text,"deletedAt" timestamp,"isOffline" bool default false,"stackId" int,thumbhash text,"libraryId" uuid,"isExternal" bool,"originalPath" text,"backupOriginalPath" text);
 CREATE TEMP TABLE library(id uuid,"deletedAt" timestamp);
 CREATE TEMP TABLE asset_job_status("assetId" int,"metadataExtractedAt" timestamp,"facesRecognizedAt" timestamp,"ocrAt" timestamp,"duplicatesDetectedAt" timestamp);
 CREATE TEMP TABLE asset_exif("assetId" int);
 CREATE TEMP TABLE asset_file("assetId" int,type text);
 CREATE TEMP TABLE smart_search("assetId" int);
 CREATE TEMP TABLE fork_photo_edit_version(id int,kind text);
 CREATE TEMP TABLE asset_face(id int,"assetId" int,"personGroupId" int,"deletedAt" timestamp,"isVisible" bool,"sourceType" text);
 CREATE TEMP TABLE fork_asset_task_status("assetId" int,"taskName" text,status text,"errorMessage" text,attempts int default 0,"queuedAt" timestamp,"completedAt" timestamp,"failedAt" timestamp,"updatedAt" timestamp,primary key("assetId","taskName"));
 INSERT INTO asset(id,type,visibility,"deletedAt") VALUES
 (1,'IMAGE','timeline',null),(2,'VIDEO','archive',null),(3,'VIDEO','hidden',null),(4,'IMAGE','timeline',now()),(5,'IMAGE','archive',null);
 INSERT INTO asset_job_status("assetId","metadataExtractedAt") VALUES(1,now()),(2,now()),(3,now()),(4,now());
 INSERT INTO fork_asset_task_status VALUES(2,'metadata-extraction','failed',null),(3,'metadata-extraction','failed',null);
 INSERT INTO library VALUES('00000000-0000-4000-8000-000000000001',null);
 `)
	if err != nil {
		t.Fatal(err)
	}
	store := MediaStore{q: sqlcgen.New(conn)}
	p, err := store.MetadataQueueProgress(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Total != 3 || p.Completed != 1 || p.Failed != 1 || p.NotStarted != 1 || len(p.Pipeline) != 8 || p.Pipeline["library"].Total != 3 || p.Pipeline["thumbnailGeneration"].Total != 3 || p.Pipeline["nikonPairing"].Total != 2 {
		t.Fatalf("unexpected coverage: %+v", p)
	}
	p, err = store.MetadataQueueProgress(ctx, []domain.LibraryImportPath{{LibraryID: "00000000-0000-4000-8000-000000000001", Path: "pending.jpg"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Pipeline["library"].Total != 4 || p.Pipeline["library"].Queued != 1 || p.Total != 3 || p.Pipeline["thumbnailGeneration"].Total != 3 {
		t.Fatalf("pending path counted outside ingest: %+v", p)
	}

	_, err = conn.Exec(ctx, `INSERT INTO asset_face SELECT i,1,CASE WHEN i=1 THEN 7 END,NULL,true,'machine-learning' FROM generate_series(1,6) i;
 INSERT INTO asset_face VALUES(7,3,NULL,NULL,true,'machine-learning'),(8,1,NULL,NULL,true,'exif'),(9,1,NULL,now(),true,'machine-learning')`)
	if err != nil {
		t.Fatal(err)
	}
	for _, write := range []struct {
		id     int
		status string
	}{{2, "failed"}, {2, "completed"}, {2, "completed"}, {3, "failed"}, {4, "queued"}, {5, "completed"}, {7, "completed"}, {8, "completed"}, {9, "completed"}} {
		if _, err = conn.Exec(ctx, recordRecognitionSQL, write.id, write.status); err != nil {
			t.Fatal(err)
		}
	}
	p, err = store.MetadataQueueProgress(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	faces := p.Pipeline["facialRecognition"]
	if faces.Total != 6 || faces.Completed != 3 || faces.Assigned == nil || *faces.Assigned != 1 || faces.Failed != 1 || faces.Queued != 1 || faces.NotStarted != 1 {
		t.Fatalf("unexpected recognition coverage: %+v", faces)
	}
	var n int
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM fork_asset_task_status WHERE "taskName" LIKE 'facial-recognition:%'`).Scan(&n); err != nil || n != 5 {
		t.Fatalf("ledger rows=%d err=%v", n, err)
	}
}
