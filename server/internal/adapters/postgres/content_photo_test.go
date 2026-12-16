package postgres

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/domain"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPhotoInventoryOwnedDatabase 在专属空 PostgreSQL 验证照片覆盖、回收站/视频排除和提交事务门槛。
// t 只使用显式 loopback 测试库及本地合成文件；不读取生产资产或修改全库封存标记。
func TestPhotoInventoryOwnedDatabase(t *testing.T) {
	address := os.Getenv("UNIMICH_CONTENT_TEST_URL")
	if address == "" {
		t.Skip("Owned photo PostgreSQL harness required")
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() != "127.0.0.1" || !strings.HasPrefix(parsed.Path, "/unimich_content_test_") {
		t.Fatal("Owned photo database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var tables int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='public'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("Empty photo database required")
	}
	ddl, err := os.ReadFile(os.Getenv("UNIMICH_CONTENT_TEST_DDL"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid NOT NULL,"updateId" uuid NOT NULL DEFAULT gen_random_uuid(),
 type text DEFAULT 'IMAGE',status text DEFAULT 'active',"deletedAt" timestamptz,"isOffline" boolean DEFAULT false,
 "originalPath" text NOT NULL DEFAULT '',checksum bytea,"contentChecksum" bytea,"backupChecksum" bytea,"backupMetadata" bytea,"backupSourceId" uuid,"libraryId" uuid);
 CREATE TABLE fork_iphone_source_snapshot("sourceId" uuid,checksum bytea,path text);`+string(ddl)); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO fork_content_catalog("fingerprintVersion") VALUES(1);`); err != nil {
		t.Fatal(err)
	}
	catalog := NewContentCatalog(pool)
	q := sqlcgen.New(pool)
	dir := t.TempDir()
	files, err := storage.NewContentFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	data := []byte("synthetic photo complete file identity")
	e, err := domain.InspectContent(data)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "original.jpg")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	const original = "00000000-0000-4000-8000-000000000001"
	const uploaded = "00000000-0000-4000-8000-000000000002"
	if _, err = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId","originalPath",checksum) VALUES($1,$1,$2,$3);
 `, original, path, e.FileSHA1); err != nil {
		t.Fatal(err)
	}
	if _, err = catalog.PhotoInventoryGeneration(ctx); err == nil {
		t.Fatal("Unindexed photo accepted")
	}
	source, err := catalog.InventorySource(ctx, original)
	if err != nil {
		t.Fatal(err)
	}
	record, err := files.InspectInventory(ctx, source)
	if err != nil || record.Failure != "" {
		t.Fatal("Synthetic inspection failed")
	}
	// 同一资产的不同半份证据不能累加，也不能提前推进全库进度。
	assertCoverage := func(ready int64) {
		t.Helper()
		counts, err := catalog.ContentIndexCounts(ctx)
		if err != nil || counts.Total != 1 || counts.Ready != ready || counts.Pending != 1-ready {
			t.Fatalf("Unexpected inventory coverage: %+v, %v", counts, err)
		}
	}
	for _, missing := range []string{"sha1", "sha256", "fingerprint"} {
		partial := record
		switch missing {
		case "sha1":
			partial.Evidence.FileSHA1 = nil
		case "sha256":
			partial.Evidence.FileSHA256 = nil
		case "fingerprint":
			partial.Evidence.Fingerprint = ""
		}
		if ok, cause := catalog.RecordInventory(ctx, partial); ok || cause == nil {
			t.Fatalf("Accepted evidence without %s", missing)
		}
		assertCoverage(0)
	}
	if ok, err := catalog.RecordInventory(ctx, record); err != nil || !ok {
		t.Fatal("Synthetic evidence missing")
	}
	assertCoverage(1)
	// 重入时即使自动解析给出本体候选，也必须沿用已落盘的整文件枚举。
	changed := record
	changed.Evidence.Kind, changed.Evidence.Format, changed.Evidence.Fingerprint = "image-body", "JPEG", strings.Repeat("a", 64)
	if ok, cause := catalog.RecordInventory(ctx, changed); cause != nil || !ok {
		t.Fatal("Recorded whole-file method was not retained")
	}
	pinned, cause := catalog.PinEvidence(ctx, changed.Evidence)
	if cause != nil || pinned.Kind != "whole-file" || pinned.Fingerprint != e.Fingerprint {
		t.Fatal("Upload silently changed recorded method")
	}
	failed := record
	failed.Failure = "source-unreadable"
	if ok, cause := catalog.RecordInventory(ctx, failed); cause != nil || !ok {
		t.Fatal("Failure record was not persisted")
	}
	assertCoverage(0)
	var method, hash string
	if cause = pool.QueryRow(ctx, `SELECT kind,encode("fileSHA256",'hex') FROM fork_content_index WHERE "assetId"=$1`, original).Scan(&method, &hash); cause != nil || method != "whole-file" || hash == "" {
		t.Fatal("Failure erased recorded method")
	}
	if ok, cause := catalog.RecordInventory(ctx, changed); cause != nil || !ok {
		t.Fatal("Failed entry lost its previous method on reentry")
	}
	assertCoverage(1)
	generation, err := catalog.PhotoInventoryGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 未完成视频和已回收的缺失原片不能阻挡有效照片；同样不能成为候选。
	if _, err = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId",type,status,"deletedAt","isOffline") VALUES
 ('10000000-0000-4000-8000-000000000001',$1,'VIDEO','active',NULL,false),
 ('10000000-0000-4000-8000-000000000002',$1,'IMAGE','trashed',now(),true),
 ('10000000-0000-4000-8000-000000000003',$1,'IMAGE','active',now(),true);`, original); err != nil {
		t.Fatal(err)
	}
	if _, err = catalog.PhotoInventoryGeneration(ctx); err != nil {
		t.Fatal("Video or trash blocked photo scope")
	}
	candidates, err := catalog.PhotoCandidates(ctx, e)
	if err != nil || len(candidates) != 1 || candidates[0].Source.ID != original {
		t.Fatal("Photo candidate scope differs")
	}
	lease, err := catalog.Lock(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	contentPath, err := files.Publish(ctx, path, e)
	if err != nil {
		t.Fatal(err)
	}
	object, err := lease.Publish(ctx, contentPath, e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE fork_content_catalog SET generation=generation+1`); err != nil {
		t.Fatal(err)
	}
	input := domain.MediaCreate{File: domain.StagedMedia{Path: path, Name: "uploaded.jpg", Type: "IMAGE", Hash: e.FileSHA1, Size: e.Size}, Content: &domain.ContentBinding{PhotoOnly: true, Generation: generation, Object: *object, Evidence: e}}
	// 新上传尚未提交版本前算作缺证据；提交方法必须在同一事务先写版本再检查覆盖。
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO asset(id,"ownerId","originalPath",checksum) VALUES($1,$2,$3,$4)`, uploaded, original, path, e.FileSHA1); err != nil {
		t.Fatal(err)
	}
	if err = commitMediaContent(ctx, sqlcgen.New(tx), uploaded, input); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if sealed, err := catalog.InventorySealed(ctx); err != nil || sealed {
		t.Fatal("Photo upload forged full-library seal")
	}
	// 新有效照片缺失会立即关门；恢复到回收站后覆盖恢复。在线标志不能被跳过。
	if _, err = pool.Exec(ctx, `UPDATE asset SET status='active',"deletedAt"=NULL WHERE id='10000000-0000-4000-8000-000000000002'`); err != nil {
		t.Fatal(err)
	}
	if _, err = catalog.PhotoInventoryGeneration(ctx); err == nil {
		t.Fatal("Offline active photo bypassed coverage")
	}
	if _, err = pool.Exec(ctx, `UPDATE asset SET status='trashed',"deletedAt"=now() WHERE id='10000000-0000-4000-8000-000000000002'`); err != nil {
		t.Fatal(err)
	}
	if _, err = catalog.PhotoInventoryGeneration(ctx); err != nil {
		t.Fatal(err)
	}
	if pending, err := q.PhotoInventoryPendingCount(ctx, 1); err != nil || pending != 0 {
		t.Fatal("Committed photo version is not covered")
	}
	// 分类型门禁不把另一类的缺口当作本类型失败，也不伪造全库封存。
	if _, err = catalog.MediaInventoryGeneration(ctx, "IMAGE"); err != nil {
		t.Fatal("Video gap disabled image coverage", err)
	}
	if _, err = catalog.MediaInventoryGeneration(ctx, "VIDEO"); err == nil {
		t.Fatal("Unverified video considered ready")
	}
	if _, err = catalog.MediaInventoryGeneration(ctx, "AUDIO"); err == nil {
		t.Fatal("Unknown media scope accepted")
	}

	// 已核验照片和当前版本不进入恢复计划，未知视频及离线失败项仍保留。
	if _, err = pool.Exec(ctx, `ALTER TABLE asset ADD COLUMN "fileCreatedAt" timestamptz DEFAULT now(),ADD COLUMN "createdAt" timestamptz DEFAULT now()`); err != nil {
		t.Fatal(err)
	}
	pendingPlan, err := catalog.PlanPendingInventory(ctx)
	if err != nil || len(pendingPlan) != 3 {
		t.Fatal("Pending plan repeated verified sources or omitted failures", len(pendingPlan), err)
	}
	for _, item := range pendingPlan {
		if item.ID == original || item.ID == uploaded {
			t.Fatal("Verified source selected again")
		}
	}
	// 挂载标识变化不影响字节证据。时间或摘要变化仍要求重新读取。
	fs, err := files.InventoryFilesystem(ctx, source)
	if err != nil || fs == "" {
		t.Fatal(err)
	}
	originalSignature := record.Signature
	_, suffix, ok := strings.Cut(originalSignature, ":")
	if !ok {
		t.Fatal("Invalid fixture signature")
	}
	record.Signature = "0:" + suffix
	record.Filesystem = fs
	if ok, err = catalog.RecordInventory(ctx, record); err != nil || !ok {
		t.Fatal(err)
	}
	source.Filesystem = fs
	if valid, err := catalog.ContentIndexSignature(ctx, source, originalSignature); err != nil || !valid {
		t.Fatal("Device-only change invalidated same filesystem", err)
	}
	source.Filesystem = "fs1:other-volume"
	if valid, err := catalog.ContentIndexSignature(ctx, source, originalSignature); err != nil || !valid {
		t.Fatal("Volume identity was used as content identity", err)
	}
	source.Filesystem = fs
	parts := strings.Split(originalSignature, ":")
	parts[3] += "0"
	if valid, err := catalog.ContentIndexSignature(ctx, source, strings.Join(parts, ":")); err != nil || valid {
		t.Fatal("Changed timestamp reused evidence", err)
	}
	record.Filesystem = ""
	if ok, err = catalog.RecordInventory(ctx, record); err != nil || !ok {
		t.Fatal(err)
	}
	if valid, err := catalog.ContentIndexSignature(ctx, source, originalSignature); err != nil || !valid {
		t.Fatal("Remount invalidated legacy binary evidence", err)
	}
	if match, err := catalog.InventoryBytesMatch(ctx, record); err != nil || !match {
		t.Fatal("Revalidated file rejected", err)
	}
	differentDigest := record
	differentDigest.Evidence.FileSHA256 = append([]byte(nil), record.Evidence.FileSHA256...)
	differentDigest.Evidence.FileSHA256[0] ^= 1
	if match, err := catalog.InventoryBytesMatch(ctx, differentDigest); err != nil || match {
		t.Fatal("Different binary accepted", err)
	}
	for _, checksum := range [][]byte{nil, []byte("wrong")} {
		stale := source
		stale.Checksum = checksum
		if valid, err := catalog.ContentIndexSignature(ctx, stale, originalSignature); err != nil || valid {
			t.Fatal("Missing or different digest reused cached evidence", err)
		}
	}
	record.Signature = originalSignature
	record.Filesystem = fs
	if ok, err = catalog.RecordInventory(ctx, record); err != nil || !ok {
		t.Fatal(err)
	}

	// 真实复现：历史照片失效，免传事务仍失败，独立完整上传可原子提交。
	if _, err = pool.Exec(ctx, `UPDATE fork_content_index SET status='changed' WHERE "assetId"=$1`, original); err != nil {
		t.Fatal(err)
	}
	if _, err = catalog.MediaInventoryGeneration(ctx, "IMAGE"); err == nil {
		t.Fatal("Invalid inventory allowed proof")
	}
	for _, multipart := range []bool{false, true} {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		var id string
		if err = tx.QueryRow(ctx, `INSERT INTO asset(id,"ownerId","originalPath",checksum) VALUES(gen_random_uuid(),$1,$2,$3) RETURNING id`, original, path, e.FileSHA1).Scan(&id); err != nil {
			t.Fatal(err)
		}
		input.File.Multipart = multipart
		err = commitMediaContent(ctx, sqlcgen.New(tx), id, input)
		if !multipart {
			if fault, ok := err.(*domain.Fault); !ok || fault.Kind != domain.Unavailable {
				t.Fatal("Proof committed with stale inventory", err)
			}
			if err = tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
		} else {
			if err != nil {
				t.Fatal("Unrelated photo blocked upload", err)
			}
			if err = tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(verified, failed int) {
		t.Helper()
		v, f, err := catalog.RecheckPhotos(ctx, files)
		if err != nil || v != verified || f != failed {
			t.Fatal("Unexpected incremental result", v, f, err)
		}
	}
	check(1, 0)
	check(0, 0)
	if _, err = catalog.MediaInventoryGeneration(ctx, "IMAGE"); err != nil {
		t.Fatal(err)
	}
	// 文件临时不可读，失败不能冒充成功，冷却期不重复读取，恢复后只补一次。
	if _, err = pool.Exec(ctx, `UPDATE fork_content_index SET status='changed' WHERE "assetId"=$1`, original); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path, path+".offline"); err != nil {
		t.Fatal(err)
	}
	check(0, 1)
	check(0, 0)
	if _, err = catalog.MediaInventoryGeneration(ctx, "IMAGE"); err == nil {
		t.Fatal("Missing source reported ready")
	}
	if err = os.Rename(path+".offline", path); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE fork_content_index SET "checkedAt"=now()-interval '6 minutes' WHERE "assetId"=$1`, original); err != nil {
		t.Fatal(err)
	}
	check(1, 0)
	check(0, 0)
}
