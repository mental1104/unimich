package postgres

import (
	"bytes"
	"context"
	"crypto/sha1"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// TestPhotoOriginalOwnedDatabase 在自有空库验证同资产 COW、旧引用、重放、越权、CAS 及配额回滚。
func TestPhotoOriginalOwnedDatabase(t *testing.T) {
	address := os.Getenv("UNIMICH_CONTENT_TEST_URL")
	if address == "" {
		t.Skip("Owned PostgreSQL harness required")
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/unimich_content_test_") {
		t.Fatal("Owned database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var count int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='public'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("Empty owned database required")
	}
	ddl, err := os.ReadFile(os.Getenv("UNIMICH_CONTENT_TEST_DDL"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid NOT NULL,type text DEFAULT 'IMAGE',"originalPath" text DEFAULT '',"originalFileName" text DEFAULT '',checksum bytea,"libraryId" uuid,"livePhotoVideoId" uuid,"deletedAt" timestamptz,"isOffline" boolean DEFAULT false,"isFavorite" boolean DEFAULT false,"isExternal" boolean DEFAULT false,"isEdited" boolean DEFAULT false,is_raw boolean GENERATED ALWAYS AS (lower(right("originalFileName",4))='.nef') STORED,"updateId" uuid DEFAULT gen_random_uuid(),"updatedAt" timestamptz DEFAULT now(),"createdAt" timestamptz DEFAULT now(),"fileCreatedAt" timestamptz DEFAULT now(),"fileModifiedAt" timestamptz DEFAULT now(),"localDateTime" timestamptz DEFAULT now(),duration integer,thumbhash bytea,"stackId" uuid,"duplicateId" uuid,status text DEFAULT 'active',visibility text DEFAULT 'timeline',width integer,height integer,"checksumAlgorithm" text DEFAULT 'SHA1',"contentChecksum" bytea,"clientChecksum" bytea,"backupMetadata" bytea,"backupOriginalPath" text,"backupChecksum" bytea,"backupSourceId" uuid,UNIQUE("ownerId",checksum));
 CREATE TABLE "user"(id uuid PRIMARY KEY,"quotaUsageInBytes" bigint DEFAULT 0,"quotaSizeInBytes" bigint);
 CREATE TABLE asset_exif("assetId" uuid PRIMARY KEY,"fileSizeInByte" bigint,latitude float8,longitude float8,"lockedProperties" varchar[],
  "dateTimeOriginal" timestamptz,"timeZone" text,city text,state text,country text,iso integer,"fNumber" float8,"focalLength" float8,"exposureTime" text);
 CREATE TABLE asset_metadata ("assetId" uuid,key text,value jsonb,PRIMARY KEY("assetId",key));
 CREATE TABLE asset_edit("assetId" uuid);
 CREATE TABLE asset_file("assetId" uuid,type text,path text,"isEdited" boolean);
 CREATE TABLE fork_iphone_source_snapshot("sourceId" uuid,checksum bytea,path text);`+string(ddl))
	if err != nil {
		t.Fatal(err)
	}
	q := sqlcgen.New(pool)
	s := &MediaStore{pool: pool, q: q}
	catalog := NewContentCatalog(pool)
	object := func(text string) domain.ContentBinding {
		t.Helper()
		e, err := domain.InspectContent([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		lease, err := catalog.Lock(ctx, e)
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Close()
		o, err := lease.Publish(ctx, "/synthetic/"+e.Fingerprint, e)
		if err != nil {
			t.Fatal(err)
		}
		return domain.ContentBinding{Object: *o, Evidence: e}
	}
	old := object("old synthetic original bytes")
	next := object("new edited synthetic original bytes")
	owner, asset, operation := domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID()
	if _, err = pool.Exec(ctx, `INSERT INTO "user"(id,"quotaUsageInBytes")VALUES($1,$2)`, owner, old.Evidence.Size); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId",checksum,"originalPath")VALUES($1,$2,$3,'/synthetic/photo.png')`, asset, owner, old.Evidence.FileSHA1); err != nil {
		t.Fatal(err)
	}
	source := func() domain.AssetDetail {
		t.Helper()
		r, e := q.AssetDetail(ctx, asset)
		if e != nil {
			t.Fatal(e)
		}
		return assetReadModel(r)
	}
	original := source()
	_, sourceVersion, _, err := s.PhotoEditOriginalRevision(ctx, owner, asset, operation)
	if err != nil {
		t.Fatal(err)
	}
	otherAsset, otherOwner := domain.NewFutoUUID(), domain.NewFutoUUID()
	if _, err = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId",checksum,"originalPath")VALUES($1,$2,$3,$4)`, otherAsset, otherOwner, old.Evidence.FileSHA1, original.OriginalPath); err != nil {
		t.Fatal(err)
	}
	if err = s.PreservePhotoEditOriginal(ctx, original, old, sourceVersion); err != nil {
		t.Fatal(err)
	}
	if resolved, e := catalog.ContentForPath(ctx, original.OriginalPath); e != nil || resolved != nil {
		t.Fatal("Checkpoint redirected shared legacy path", e)
	}
	if _, err = pool.Exec(ctx, `UPDATE asset SET "backupSourceId"=$1,"contentChecksum"=$2 WHERE id=$3`, asset, old.Evidence.FileSHA1, otherAsset); err != nil {
		t.Fatal(err)
	}
	if err = s.ReplacePhotoEditOriginal(ctx, original, operation, 0, next, "edit.png", "/synthetic/current/edit.png", sourceVersion); err == nil {
		t.Fatal("Unprotected source references accepted")
	}
	if _, err = pool.Exec(ctx, `UPDATE asset SET "backupSourceId"=NULL,"contentChecksum"=NULL WHERE id=$1`, otherAsset); err != nil {
		t.Fatal(err)
	}
	if err = s.ReplacePhotoEditOriginal(ctx, original, operation, 0, next, "edit.png", "/synthetic/current/edit.png", sourceVersion); err != nil {
		t.Fatal(err)
	}
	if n, _, applied, err := s.PhotoEditOriginalRevision(ctx, owner, asset, operation); err != nil || n != 2 || !applied {
		t.Fatal(n, applied, err)
	}
	if err = s.ReplacePhotoEditOriginal(ctx, original, operation, 0, next, "edit.png", "/synthetic/current/edit.png", sourceVersion); err != nil {
		t.Fatal("Replay failed", err)
	}
	if resolved, e := catalog.ContentForPath(ctx, original.OriginalPath); e != nil || resolved != nil {
		t.Fatal("COW redirected another owner", e)
	}
	var usage int64
	if err = pool.QueryRow(ctx, `SELECT "quotaUsageInBytes" FROM "user" WHERE id=$1`, owner).Scan(&usage); err != nil || usage != next.Evidence.Size {
		t.Fatal("Replay accounting", usage, err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM fork_asset_version WHERE "assetId"=$1`, asset).Scan(&count); err != nil || count != 2 {
		t.Fatal("Original history lost or replay appended", count, err)
	}
	if err = s.ReplacePhotoEditOriginal(ctx, source(), domain.NewFutoUUID(), 1, old, "old.png", "/synthetic/stale.png", ""); err == nil {
		t.Fatal("Stale revision accepted")
	}
	foreign := source()
	foreign.OwnerID = domain.NewFutoUUID()
	if err = s.ReplacePhotoEditOriginal(ctx, foreign, domain.NewFutoUUID(), 2, old, "old.png", "/synthetic/foreign.png", ""); err == nil {
		t.Fatal("Foreign owner accepted")
	}
	larger := object(strings.Repeat("large edited original", 100))
	if _, err = pool.Exec(ctx, `UPDATE "user" SET "quotaSizeInBytes"="quotaUsageInBytes" WHERE id=$1`, owner); err != nil {
		t.Fatal(err)
	}
	denied := domain.NewFutoUUID()
	if err = s.ReplacePhotoEditOriginal(ctx, source(), denied, 2, larger, "large.png", "/synthetic/large.png", ""); err == nil {
		t.Fatal("Quota allowed")
	}
	if n, _, applied, err := s.PhotoEditOriginalRevision(ctx, owner, asset, denied); err != nil || n != 2 || applied {
		t.Fatal("Quota rejection left committed revision", n, applied, err)
	}
	if err = pool.QueryRow(ctx, `SELECT "quotaUsageInBytes" FROM "user" WHERE id=$1`, owner).Scan(&usage); err != nil || usage != next.Evidence.Size {
		t.Fatal("Rejected quota changed usage", usage, err)
	}
	library := domain.NewFutoUUID()
	if _, err = pool.Exec(ctx, `UPDATE asset SET "libraryId"=$2,"isExternal"=true WHERE id=$1`, asset, library); err != nil {
		t.Fatal(err)
	}
	worker := NewIdentityStore(pool)
	if paths, e := worker.FilterWorkerLibraryNewPaths(ctx, library, []string{original.OriginalPath}); e != nil || len(paths) != 0 {
		t.Fatal("Rescan reimported original", paths, e)
	}
	pub, e := worker.PublishWorkerLibraryAssets(ctx, []ports.WorkerLibraryImport{{OwnerID: owner, LibraryID: library, OriginalPath: original.OriginalPath}}, false)
	if e != nil || len(pub.Created) != 0 {
		t.Fatal("Queued import reintroduced original", pub, e)
	}
	if rows, err := worker.WorkerLibrarySyncAssets(ctx, []string{asset}); err != nil || len(rows) != 0 {
		t.Fatal("Library scan overwrote a COW original", rows, err)
	}
	if row, err := worker.WorkerLibraryPathAsset(ctx, library, original.OriginalPath); err != nil || row != nil {
		t.Fatal("Watch unlink found protected original", err)
	}
	if err = worker.RemoveWorkerLibraryAsset(ctx, asset); err != nil {
		t.Fatal(err)
	}
	if _, err = q.AssetDetail(ctx, asset); err != nil {
		t.Fatal("Watch unlink deleted retained original", err)
	}

	offline := true
	if err = worker.PatchWorkerLibraryAssets(ctx, []string{asset}, ports.WorkerLibraryPatch{Offline: &offline}); err != nil {
		t.Fatal(err)
	}
	if err = worker.SetWorkerLibraryAssetChecksum(ctx, asset, old.Evidence.FileSHA1); err != nil {
		t.Fatal(err)
	}
	if count, err := worker.OfflineWorkerLibraryOutsideScope(ctx, library, func(string) (bool, error) { return false, nil }, time.Now()); err != nil || count != 0 {
		t.Fatal("Scope refresh changed retained original", count, err)
	}
	protectedRow, err := q.AssetDetail(ctx, asset)
	if err != nil || protectedRow.IsOffline || protectedRow.DeletedAt != nil || protectedRow.ContentChecksum != nil {
		t.Fatal("Library patch changed retained original", err)
	}
	if err = s.ReplacePhotoEditOriginal(ctx, source(), domain.NewFutoUUID(), 2, larger, "external-edit.png", "/synthetic/external-edit.png", ""); err != nil {
		t.Fatal("External COW", err)
	}
	external, err := q.AssetDetail(ctx, asset)
	if err != nil || !bytes.Equal(external.ContentChecksum, larger.Evidence.FileSHA1) {
		t.Fatal("External checksum did not follow COW", err)
	}
	race := domain.NewFutoUUID()
	if _, err = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId",checksum,"originalPath")VALUES($1,$2,$3,'/synthetic/race.png')`, race, owner, old.Evidence.FileSHA1); err != nil {
		t.Fatal(err)
	}
	if _, err = q.InsertContentVersion(ctx, sqlcgen.InsertContentVersionParams{AssetId: race, ContentId: old.Object.ID, Revision: 1, FileSHA1: old.Evidence.FileSHA1, FileSHA256: old.Evidence.FileSHA256, FileSize: old.Evidence.Size, Recovery: old.Evidence.Recovery}); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT id FROM asset WHERE id=$1 FOR UPDATE`, race); err != nil {
		t.Fatal(err)
	}
	wc := pool.Config()
	wc.ConnConfig.RuntimeParams["application_name"] = "unimich-cow-guard-test"
	wc.MaxConns = 1
	wp, err := pgxpool.NewWithConfig(ctx, wc)
	if err != nil {
		t.Fatal(err)
	}
	defer wp.Close()
	done := make(chan error, 1)
	go func() { done <- NewIdentityStore(wp).RemoveWorkerLibraryAsset(ctx, race) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var blocked bool
		if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE application_name='unimich-cow-guard-test' AND wait_event_type='Lock')`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Library removal never waited on the asset lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	tq := q.WithTx(tx)
	if err = tq.RetainPreviousContentVersion(ctx, race); err != nil {
		t.Fatal(err)
	}
	if _, err = tq.InsertContentVersion(ctx, sqlcgen.InsertContentVersionParams{AssetId: race, ContentId: next.Object.ID, Revision: 2, FileSHA1: next.Evidence.FileSHA1, FileSHA256: next.Evidence.FileSHA256, FileSize: next.Evidence.Size, Recovery: next.Evidence.Recovery}); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE asset SET "updatedAt"=clock_timestamp() WHERE id=$1`, race); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if _, err = q.AssetDetail(ctx, race); err != nil {
		t.Fatal("Concurrent library unlink deleted the new COW version", err)
	}

	if _, err = pool.Exec(ctx, `UPDATE asset SET "contentChecksum"=$2 WHERE id=$1`, asset, old.Evidence.FileSHA1); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO fork_iphone_source_snapshot("sourceId",checksum,path) VALUES($1,$2,'/synthetic/old-snapshot.png')`, asset, old.Evidence.FileSHA1); err != nil {
		t.Fatal(err)
	}
	if used, e := worker.WorkerRetainedOriginalInUse(ctx, original.OriginalPath); e != nil || !used {
		t.Fatal("Retained alias was ignored", used, e)
	}
	if _, e := pool.Exec(ctx, `DELETE FROM asset WHERE id=$1`, otherAsset); e != nil {
		t.Fatal(e)
	}
	if used, e := worker.WorkerRetainedOriginalInUse(ctx, original.OriginalPath); e != nil || !used {
		t.Fatal("COW backup path was ignored", used, e)
	}
	projectionID := domain.NewFutoUUID()
	pathHash := sha1.Sum([]byte("synthetic external logical path identity"))
	if _, e := pool.Exec(ctx, `INSERT INTO asset(id,"ownerId","libraryId",checksum,"clientChecksum","contentChecksum","originalPath")VALUES($1,$2,$3,$4,$5,$5,'/synthetic/projection.png')`, projectionID, owner, library, pathHash[:], old.Evidence.FileSHA1); e != nil {
		t.Fatal(e)
	}
	projectedRow, e := q.AssetDetail(ctx, projectionID)
	if e != nil {
		t.Fatal(e)
	}
	projected := assetReadModel(projectedRow)
	if !bytes.Equal(projected.Hash, old.Evidence.FileSHA1) {
		t.Fatal("External projected source identity missing")
	}
	if e = s.PreservePhotoEditOriginal(ctx, projected, old, projectedRow.UpdateId); e != nil {
		t.Fatal("Projected original rejected", e)
	}
	if e = s.ReplacePhotoEditOriginal(ctx, projected, domain.NewFutoUUID(), 0, next, "projected-edit.png", "/synthetic/projected-edit.png", projectedRow.UpdateId); e != nil {
		t.Fatal("Projected source CAS rejected", e)
	}
	selected, err := s.AssetFile(ctx, asset, "original", false)
	if err != nil || selected.OriginalPath != source().OriginalPath || !selected.ContentOriginal || selected.RestoreRequired {
		t.Fatal("Snapshot bypassed current content version", selected, err)
	}

	t.Run("GeoFillVersion", func(t *testing.T) {
		testGeoFillOriginal(t, ctx, s, old, larger)
	})
}
