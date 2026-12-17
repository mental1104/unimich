//go:build linux

package postgres

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/transport/httpapi"
)

func TestPendingCorrectionTarget(t *testing.T) {
	const game = `{"directory":{"path":"/library/game","recursive":true},"fileName":{"operator":"startsWith","values":["12345_"]}}`
	const photo = "20261208160739_1.jpg"
	for _, test := range []struct{ rule, from, action, want string }{
		{game, "/library/inbox/12345_" + photo, "directory", "/library/game/12345_" + photo},
		{game, "/library/game/sub/" + photo, "prefix", "/library/game/sub/12345_" + photo},
		{game, "/library/gameplay/" + photo, "prefix", ""},
		{game, "/library/inbox/" + photo, "prefix", ""},
		{game, "/library/inbox/" + photo, "directory", ""},
		{game, "/library/game/foreign.jpg", "prefix", ""},
		{game, "/library/game/12345_" + photo, "prefix", ""},
		{game, "/library/game/sub/12345_" + photo, "directory", ""},
		{`{"directory":{"path":"/library/mail/../game"}}`, "/library/a.jpg", "directory", ""},
		{`{"directory":{"path":"/**/game"}}`, "/library/a.jpg", "directory", ""},
		{`{"directory":{"path":"/library/game"},"rating":5}`, "/library/a.jpg", "directory", ""},
		{`{"directory":{"path":"/library/game"},"mediaType":"image"}`, "/library/a.jpg", "directory", "/library/game/a.jpg"},
		{`{"directory":{"path":"/library/game"},"mediaType":"video"}`, "/library/a.jpg", "directory", ""},
	} {
		if got := correctionTarget([]byte(test.rule), test.from, test.action, "IMAGE"); got != test.want {
			t.Errorf("target for %s %s = %q, want %q", test.from, test.action, got, test.want)
		}
	}
	video := `{"directory":{"path":"/library/video"},"mediaType":"video"}`
	if got := correctionTarget([]byte(video), "/library/inbox/a.mp4", "directory", "VIDEO"); got != "/library/video/a.mp4" {
		t.Fatalf("video directory target = %q", got)
	}
	for _, rule := range []string{`{"directory":{"path":"/library/video"}}`, `{"directory":{"path":"/library/video"},"mediaType":"image"}`} {
		if got := correctionTarget([]byte(rule), "/library/inbox/a.mp4", "directory", "VIDEO"); got != "" {
			t.Fatalf("untyped or image rule accepted for video: %q", got)
		}
	}
	if got := correctionTarget([]byte(video), "/library/inbox/a.mp4", "prefix", "VIDEO"); got != "" {
		t.Fatalf("video prefix accepted: %q", got)
	}
}

// 只接受本机一次性空库。用户行锁固定在 public."user"，不能在共享库中用临时表替代。
func TestPendingCorrectionDatabase(t *testing.T) {
	dsn := os.Getenv("UNIMICH_PENDING_CORRECTION_TEST_URL")
	if dsn == "" {
		t.Skip("requires dedicated Linux PostgreSQL")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil || cfg.ConnConfig.Host != "127.0.0.1" || cfg.ConnConfig.Database != "unimich_pending_correction" {
		t.Fatal("isolated correction database required")
	}
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var isolated bool
	if err = pool.QueryRow(ctx, `SELECT current_database()='unimich_pending_correction' AND to_regclass('public.asset') IS NULL AND to_regclass('public.user') IS NULL`).Scan(&isolated); err != nil || !isolated {
		t.Fatal("empty test database required")
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, e := pool.Exec(ctx, sql, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec(`CREATE EXTENSION unaccent;
 CREATE FUNCTION f_unaccent(text) RETURNS text LANGUAGE sql IMMUTABLE AS $$SELECT unaccent($1)$$;
 CREATE TABLE "user"(id uuid primary key);
 CREATE TABLE user_metadata("userId" uuid,key varchar,value jsonb NOT NULL,primary key("userId",key));
 CREATE TABLE library(id uuid primary key,"ownerId" uuid,"importPaths" text[],"exclusionPatterns" text[] DEFAULT '{}',"deletedAt" timestamptz);
 CREATE TABLE fork_search_preset(id uuid primary key,"userId" uuid,conditions jsonb);
 CREATE TYPE asset_checksum_algorithm_enum AS ENUM ('sha1','sha1-path');
 CREATE TYPE asset_visibility_enum AS ENUM ('timeline','archive','hidden','locked');
 CREATE TABLE asset(id uuid primary key, "ownerId" uuid NOT NULL, "libraryId" uuid, "updateId" uuid default gen_random_uuid(),
 "originalPath" varchar NOT NULL,"originalFileName" varchar NOT NULL, "contentChecksum" bytea, checksum bytea NOT NULL, "backupMetadata" bytea, "clientChecksum" bytea, "updatedAt" timestamptz DEFAULT now(),
 "checksumAlgorithm" asset_checksum_algorithm_enum NOT NULL DEFAULT 'sha1-path',
 visibility asset_visibility_enum NOT NULL DEFAULT 'timeline',type varchar NOT NULL DEFAULT 'IMAGE',status text DEFAULT 'active',
 "deletedAt" timestamptz, "isExternal" bool DEFAULT true, "isOffline" bool DEFAULT false, "isEdited" bool DEFAULT false,
 is_raw bool GENERATED ALWAYS AS (lower(right("originalFileName",4)) IN ('.nef','.dng')) STORED, "backupChecksum" bytea, "backupSourceId" uuid, "backupOriginalPath" varchar, "stackId" uuid, "livePhotoVideoId" uuid);
 CREATE TABLE asset_exif("assetId" uuid primary key);
 CREATE TABLE asset_metadata("assetId" uuid REFERENCES asset(id) ON DELETE CASCADE,key varchar NOT NULL,value jsonb NOT NULL,
 "updateId" uuid NOT NULL DEFAULT gen_random_uuid(),"updatedAt" timestamptz NOT NULL DEFAULT now(),PRIMARY KEY("assetId",key));
 CREATE TABLE fork_asset_version("assetId" uuid);
 CREATE TABLE fork_asset_task_status("assetId" uuid,"taskName" text,status text,"errorMessage" text,PRIMARY KEY("assetId","taskName"));
 CREATE TABLE fork_iphone_source_snapshot("sourceId" uuid,checksum bytea,path varchar,signature text);
 CREATE TABLE fork_iphone_image_fingerprint("assetId" uuid PRIMARY KEY REFERENCES asset(id) ON DELETE CASCADE,
 "fileChecksum" bytea NOT NULL,"imageFingerprint" text NOT NULL,signature text NOT NULL,format text NOT NULL);
 CREATE TABLE fork_content_index("assetId" uuid REFERENCES asset(id) ON DELETE CASCADE,"fingerprintVersion" integer,
 status text NOT NULL,signature text,kind text,format text,fingerprint text,"fileSHA1" bytea,"fileSHA256" bytea,
 "checkedAt" timestamptz,"errorCode" text,PRIMARY KEY("assetId","fingerprintVersion"));
 CREATE TABLE fork_content_catalog("fingerprintVersion" integer PRIMARY KEY,ready boolean,generation bigint,"verifiedAt" timestamptz);
 INSERT INTO fork_content_catalog VALUES(1,true,7,now());
 CREATE FUNCTION refresh_asset_version() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN NEW."updateId"=gen_random_uuid(); RETURN NEW; END; $$;
 CREATE TRIGGER refresh_asset_version BEFORE UPDATE ON asset FOR EACH ROW EXECUTE FUNCTION refresh_asset_version();
 CREATE FUNCTION fork_content_inventory_generation() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
  IF (OLD."originalPath",OLD.checksum,OLD."contentChecksum") IS DISTINCT FROM (NEW."originalPath",NEW.checksum,NEW."contentChecksum") THEN
    UPDATE fork_content_index SET status='changed' WHERE "assetId"=NEW.id;
    UPDATE fork_content_catalog SET generation=generation+1 WHERE "fingerprintVersion"=1;
  END IF;
  RETURN NULL;
 END; $$;
 CREATE CONSTRAINT TRIGGER fork_content_inventory_generation AFTER UPDATE ON asset DEFERRABLE INITIALLY DEFERRED
 FOR EACH ROW EXECUTE FUNCTION fork_content_inventory_generation();
 CREATE TABLE album_asset("assetId" uuid);
 CREATE TABLE asset_file("assetId" uuid,type varchar);`)
	const owner = "01000000-0000-4000-8000-000000000001"
	const other = "02000000-0000-4000-8000-000000000002"
	const library = "03000000-0000-4000-8000-000000000003"
	const preset = "04000000-0000-4000-8000-000000000004"
	const asset = "05000000-0000-4000-8000-000000000005"
	const anchor = "06000000-0000-4000-8000-000000000006"
	const sibling = "07000000-0000-4000-8000-000000000007"
	const screenshot = "20261208160739_1.jpg"
	const prefix = "12345_"
	root := t.TempDir()
	inbox := filepath.Join(root, "inbox")
	target := filepath.Join(root, "game_test")
	for _, dir := range []string{inbox, target} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	rule, _ := json.Marshal(map[string]any{"directory": map[string]any{"path": target, "recursive": true}, "fileName": map[string]any{"operator": "startsWith", "values": []string{prefix}}, "mediaType": "image"})
	exec(`INSERT INTO "user" VALUES($1),($2)`, owner, other)
	exec(`INSERT INTO library(id,"ownerId","importPaths") VALUES($1,$2,$3)`, library, owner, []string{root})
	exec(`INSERT INTO fork_search_preset VALUES($1,$2,$3),($4,$2,$3)`, preset, owner, rule, sibling)
	body := []byte("synthetic image")
	digest := sha1.Sum(body)
	full := sha256.Sum256(body)
	prior := sha1.Sum([]byte("synthetic image before timeline publication"))
	signature := func(path string) string {
		t.Helper()
		sig, e := (&storage.ContentFiles{}).InventorySignature(ctx, domain.ContentInventorySource{Path: path})
		if e != nil {
			t.Fatal(e)
		}
		return sig
	}
	receipt := func(id, path string) []byte {
		t.Helper()
		sig, e := (&storage.WorkerTimelineFiles{}).WorkerTimelineSignature(ctx, path)
		if e != nil {
			t.Fatal(e)
		}
		previous := hex.EncodeToString(prior[:])
		raw, e := json.Marshal(map[string]any{
			"version": 1, "phase": "embedded", "publishedSignature": sig,
			"date": map[string]any{"instant": "2026-12-08T16:07:39Z", "source": "filename", "timeZone": "UTC", "estimated": true, "originalCaptureTimeRecovered": false},
			"plan": map[string]any{
				"stage":          filepath.Join(filepath.Dir(path), ".immich-timeline-"+id+".jpg"),
				"backup":         filepath.Join(root, "backup", id, previous+".jpg"),
				"beforeChecksum": previous, "afterChecksum": hex.EncodeToString(digest[:]),
				"signature": "pre-publication", "afterSize": len(body), "image": "fixture",
			},
		})
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	catalog := func() (int64, bool) {
		t.Helper()
		var generation int64
		var ready bool
		if e := pool.QueryRow(ctx, `SELECT generation,ready FROM fork_content_catalog WHERE "fingerprintVersion"=1`).Scan(&generation, &ready); e != nil {
			t.Fatal(e)
		}
		return generation, ready
	}
	seedIndex := func(id, path string) {
		t.Helper()
		exec(`INSERT INTO fork_content_index("assetId","fingerprintVersion",status,signature,kind,format,fingerprint,"fileSHA1","fileSHA256","checkedAt")
		SELECT id,1,'ready',jsonb_build_object('path',"originalPath",'updateId',"updateId",'file',$2::text,'filesystem','fixture')::text,
		'whole-file','binary',encode($4::bytea,'hex'),$3,$4,now() FROM asset WHERE id=$1
		ON CONFLICT ("assetId","fingerprintVersion") DO UPDATE SET status='ready',signature=excluded.signature`, id, signature(path), digest[:], full[:])
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	add := func(id, path string) {
		t.Helper()
		write(path)
		sum := sha1.Sum([]byte("path:" + path))
		exec(`INSERT INTO asset(id,"ownerId","libraryId","originalPath","originalFileName","contentChecksum",checksum) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, owner, library, path, filepath.Base(path), digest[:], sum[:])
		exec(`INSERT INTO asset_metadata("assetId",key,value) VALUES($1,'fork.timeline-date-freeze',$2)`, id, receipt(id, path))
		seedIndex(id, path)
	}
	add(anchor, filepath.Join(target, prefix+"reference.jpg"))
	store := MediaStore{pool: pool, smartFilter: func(raw []byte) (domain.StructuredSearch, error) { return httpapi.SmartShareFilter(raw) }}
	t.Run("independent confirmed video", func(t *testing.T) {
		from := filepath.Join(inbox, "video-only.mp4")
		to := filepath.Join(target, "video-only.mp4")
		videoRule, _ := json.Marshal(map[string]any{"directory": map[string]any{"path": target, "recursive": true}, "mediaType": "video"})
		exec(`UPDATE fork_search_preset SET conditions=$2 WHERE id=$1`, preset, videoRule)
		add(asset, from)
		exec(`DELETE FROM asset_metadata WHERE "assetId"=$1`, asset)
		exec(`UPDATE asset SET type='VIDEO' WHERE id=$1`, asset)
		seedIndex(asset, from)
		exec(`INSERT INTO fork_asset_task_status VALUES($1,'timeline-date-freeze','completed','TIMELINE_VIDEO_USER_CONFIRMED')`, asset)
		cmd := domain.PendingCorrection{AssetID: asset, Action: "directory"}
		exec(`INSERT INTO asset_file("assetId",type) VALUES($1,'sidecar')`, asset)
		if _, e := store.CorrectPending(ctx, owner, preset, cmd); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("video with sidecar accepted: %v", e)
		}
		exec(`DELETE FROM asset_file WHERE "assetId"=$1 AND type='sidecar'`, asset)
		exec(`UPDATE asset SET "livePhotoVideoId"=$2 WHERE id=$1`, asset, anchor)
		seedIndex(asset, from)
		if _, e := store.CorrectPending(ctx, owner, preset, cmd); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("linked video accepted: %v", e)
		}
		exec(`UPDATE asset SET "livePhotoVideoId"=NULL WHERE id=$1`, asset)
		seedIndex(asset, from)
		exec(`UPDATE fork_asset_task_status SET "errorMessage"='TIMELINE_VIDEO_MISSING' WHERE "assetId"=$1`, asset)
		if _, e := store.CorrectPending(ctx, owner, preset, cmd); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("unconfirmed video accepted: %v", e)
		}
		exec(`UPDATE fork_asset_task_status SET status='skipped',"errorMessage"='TIMELINE_VIDEO_MISSING' WHERE "assetId"=$1`, asset)
		if _, e := store.CorrectPending(ctx, owner, preset, cmd); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("missing video date accepted: %v", e)
		}
		exec(`UPDATE fork_asset_task_status SET status='skipped',"errorMessage"='TIMELINE_VIDEO_PRESENT' WHERE "assetId"=$1`, asset)
		plan, e := store.CorrectPending(ctx, owner, preset, cmd)
		if e != nil || plan.From != from || plan.To != to {
			t.Fatalf("video preview: %+v %v", plan, e)
		}
		cmd.Confirm = plan.Proof
		exec(`UPDATE fork_asset_task_status SET status='running' WHERE "assetId"=$1`, asset)
		if _, e = store.CorrectPending(ctx, owner, preset, cmd); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("running video task accepted: %v", e)
		}
		exec(`UPDATE fork_asset_task_status SET status='skipped' WHERE "assetId"=$1`, asset)
		exec(`INSERT INTO asset_metadata("assetId",key,value) VALUES($1,'fork.timeline-date-freeze','{"phase":"prepared"}')`, asset)
		if _, e = store.CorrectPending(ctx, owner, preset, cmd); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("unresolved video receipt accepted: %v", e)
		}
		exec(`DELETE FROM asset_metadata WHERE "assetId"=$1`, asset)
		result, e := store.CorrectPending(ctx, owner, preset, cmd)
		if e != nil || !result.Applied {
			t.Fatalf("video apply: %+v %v", result, e)
		}
		var valid bool
		e = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset a JOIN fork_content_index i ON i."assetId"=a.id
 WHERE a.id=$1 AND a.type='VIDEO' AND a."originalPath"=$2 AND i.status='ready' AND i.signature::jsonb->>'path'=$2
 AND i."fileSHA1"=$3 AND i."fileSHA256"=$4) AND NOT EXISTS(SELECT FROM user_metadata WHERE key=$5)`, asset, to, digest[:], full[:], "fork-pending-correction:"+asset).Scan(&valid)
		if e != nil || !valid {
			t.Fatalf("video evidence not preserved: %v", e)
		}
		if data, e := os.ReadFile(to); e != nil || !bytes.Equal(data, body) {
			t.Fatalf("video file changed: %v", e)
		}
		if e = os.Remove(to); e != nil {
			t.Fatal(e)
		}
		exec(`DELETE FROM fork_asset_task_status WHERE "assetId"=$1`, asset)
		exec(`DELETE FROM asset WHERE id=$1`, asset)
		exec(`UPDATE fork_search_preset SET conditions=$2 WHERE id=$1`, preset, rule)
	})
	t.Run("large confirmed video", func(t *testing.T) {
		from, to := filepath.Join(inbox, "large-video.mp4"), filepath.Join(target, "large-video.mp4")
		videoRule, _ := json.Marshal(map[string]any{"directory": map[string]any{"path": target, "recursive": true}, "mediaType": "video"})
		exec(`UPDATE fork_search_preset SET conditions=$2 WHERE id=$1`, preset, videoRule)
		add(asset, from)
		file, e := os.OpenFile(from, os.O_RDWR, 0)
		if e != nil {
			t.Fatal(e)
		}
		if e = file.Truncate(64*1024*1024 + 1); e != nil {
			t.Fatal(e)
		}
		one, two := sha1.New(), sha256.New()
		if _, e = io.Copy(io.MultiWriter(one, two), file); e != nil {
			t.Fatal(e)
		}
		if e = file.Close(); e != nil {
			t.Fatal(e)
		}
		sha1sum, sha256sum := one.Sum(nil), two.Sum(nil)
		exec(`DELETE FROM asset_metadata WHERE "assetId"=$1`, asset)
		exec(`UPDATE asset SET type='VIDEO',"contentChecksum"=$2 WHERE id=$1`, asset, sha1sum)
		exec(`UPDATE fork_content_index SET status='ready',signature=jsonb_build_object('path',$2::text,'updateId',(SELECT "updateId" FROM asset WHERE id=$1),'file',$3::text)::text,"fileSHA1"=$4,"fileSHA256"=$5 WHERE "assetId"=$1`, asset, from, signature(from), sha1sum, sha256sum)
		exec(`INSERT INTO fork_asset_task_status VALUES($1,'timeline-date-freeze','completed','TIMELINE_VIDEO_USER_CONFIRMED')`, asset)
		cmd := domain.PendingCorrection{AssetID: asset, Action: "directory"}
		plan, e := store.CorrectPending(ctx, owner, preset, cmd)
		if e != nil {
			t.Fatal("preview", e)
		}
		cmd.Confirm = plan.Proof
		result, e := store.CorrectPending(ctx, owner, preset, cmd)
		if e != nil || !result.Applied {
			t.Fatal("apply", e)
		}
		var valid bool
		e = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset a JOIN fork_content_index i ON i."assetId"=a.id WHERE a.id=$1 AND a."originalPath"=$2 AND i.status='ready' AND i."fileSHA1"=$3 AND i."fileSHA256"=$4)`, asset, to, sha1sum, sha256sum).Scan(&valid)
		if e != nil || !valid {
			t.Fatal("index not preserved", e)
		}
		if info, e := os.Stat(to); e != nil || info.Size() != 64*1024*1024+1 {
			t.Fatal("target changed", e)
		}
		if e = os.Remove(to); e != nil {
			t.Fatal(e)
		}
		exec(`DELETE FROM fork_asset_task_status WHERE "assetId"=$1`, asset)
		exec(`DELETE FROM asset WHERE id=$1`, asset)
		exec(`UPDATE fork_search_preset SET conditions=$2 WHERE id=$1`, preset, rule)
	})
	check := func(path string, match bool) {
		t.Helper()
		sum := sha1.Sum([]byte("path:" + path))
		var ok bool
		err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset WHERE id=$1 AND "ownerId"=$2 AND "libraryId"=$3 AND "originalPath"=$4 AND "originalFileName"=$5 AND "contentChecksum"=$6 AND checksum=$7) AND NOT EXISTS(SELECT FROM user_metadata WHERE key LIKE 'fork-pending-correction:%') AND (SELECT conditions=$8 FROM fork_search_preset WHERE id=$9)`, asset, owner, library, path, filepath.Base(path), digest[:], sum[:], rule, preset).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("unexpected asset, journal or rule state: %v", err)
		}
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, body) {
			t.Fatalf("file differs: %v", err)
		}
		err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM fork_content_index i JOIN asset a ON i."assetId"=a.id
		WHERE a.id=$1 AND i."fingerprintVersion"=1 AND i.status='ready' AND i.kind='whole-file' AND i.format='binary'
		AND i."fileSHA1"=$2 AND i."fileSHA256"=$3 AND i.fingerprint=encode($3::bytea,'hex')
		AND i.signature::jsonb->>'path'=a."originalPath" AND i.signature::jsonb->>'updateId'=a."updateId"::text
		AND i.signature::jsonb->>'file'=$4 AND i.signature::jsonb->>'filesystem'='fixture')`, asset, digest[:], full[:], signature(path)).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("fingerprint evidence not valid for current file: %v", err)
		}
		err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset_metadata WHERE "assetId"=$1 AND key='fork.timeline-date-freeze' AND value=$2)`, asset, receipt(asset, path)).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("timeline receipt not valid for current file: %v", err)
		}
		checksum, sig := prior[:], "stale"
		if match {
			checksum = digest[:]
			sig, err = (storage.WorkerIphoneReferenceServiceFiles{}).WorkerIphoneReferenceSignature(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
		}
		err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM fork_iphone_image_fingerprint WHERE "assetId"=$1 AND "fileChecksum"=$2 AND signature=$3 AND "imageFingerprint"='fixture' AND format='jpeg')`, asset, checksum, sig).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("unexpected iPhone fingerprint for matching checksum=%v: %v", match, err)
		}
	}
	t.Run("independent same-stem asset", func(t *testing.T) {
		const peer = "08000000-0000-4000-8000-000000000008"
		const peerBackup = "09000000-0000-4000-8000-000000000009"
		const impostor = "0a000000-0000-4000-8000-00000000000a"
		from, to := filepath.Join(inbox, prefix+screenshot), filepath.Join(target, prefix+screenshot)
		peerPath := strings.TrimSuffix(from, filepath.Ext(from)) + ".mp4"
		add(asset, from)
		write(peerPath)
		request := domain.PendingCorrection{AssetID: asset, Action: "directory"}
		if _, e := store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("unregistered peer accepted: %v", e)
		}
		add(peer, peerPath)
		var peerBody []byte
		for n := 0; ; n++ {
			peerBody = []byte(fmt.Sprintf("independent peer %d", n))
			sum := sha256.Sum256(peerBody)
			if bytes.Contains(sum[:], []byte{0}) {
				break
			}
		}
		if e := os.WriteFile(peerPath, peerBody, 0600); e != nil {
			t.Fatal(e)
		}
		peerSHA1, peerSHA256 := sha1.Sum(peerBody), sha256.Sum256(peerBody)
		exec(`UPDATE asset SET type='VIDEO',"contentChecksum"=$2 WHERE id=$1`, peer, peerSHA1[:])
		seedIndex(peer, peerPath)
		exec(`UPDATE fork_content_index SET "fileSHA1"=$2,"fileSHA256"=$3 WHERE "assetId"=$1`, peer, peerSHA1[:], peerSHA256[:])
		peerSnapshot := filepath.Join(root, "peer-snapshot.mp4")
		if e := os.WriteFile(peerSnapshot, peerBody, 0600); e != nil {
			t.Fatal(e)
		}
		exec(`INSERT INTO fork_iphone_source_snapshot VALUES($1,$2,$3,'fixture')`, peer, peerSHA1[:], peerSnapshot)
		exec(`UPDATE fork_content_index SET signature=jsonb_set(signature::jsonb,'{path}',to_jsonb($2::text))::text WHERE "assetId"=$1`, peer, peerSnapshot)
		exec(`INSERT INTO asset(id,"ownerId","libraryId","originalPath","originalFileName","contentChecksum",checksum,"backupSourceId") SELECT $1,"ownerId","libraryId","originalPath","originalFileName","contentChecksum",checksum,id FROM asset WHERE id=$2`, peerBackup, peer)
		p, e := store.CorrectPending(ctx, owner, preset, request)
		if e != nil || p.From != from || p.To != to || p.Proof == "" {
			t.Fatalf("independent peer rejected: %+v %v", p, e)
		}
		exec(`INSERT INTO asset_file VALUES($1,'sidecar')`, peer)
		if _, e = store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("peer with sidecar accepted: %v", e)
		}
		exec(`DELETE FROM asset_file WHERE "assetId"=$1`, peer)
		exec(`INSERT INTO asset(id,"ownerId","libraryId","originalPath","originalFileName","contentChecksum",checksum) SELECT $1,"ownerId","libraryId","originalPath","originalFileName","contentChecksum",checksum FROM asset WHERE id=$2`, impostor, peer)
		if _, e = store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("unrelated duplicate accepted: %v", e)
		}
		exec(`DELETE FROM asset WHERE id=$1`, impostor)
		exec(`UPDATE asset SET "livePhotoVideoId"=$2 WHERE id=$1`, asset, peer)
		if _, e = store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("live photo accepted: %v", e)
		}
		exec(`UPDATE asset SET "livePhotoVideoId"=NULL WHERE id=$1`, asset)
		seedIndex(asset, from)
		p, e = store.CorrectPending(ctx, owner, preset, request)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(peerPath, []byte("changed peer"), 0600); e != nil {
			t.Fatal(e)
		}
		request.Confirm = p.Proof
		if _, e = store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("changed peer accepted: %v", e)
		}
		if e = os.WriteFile(peerPath, peerBody, 0600); e != nil {
			t.Fatal(e)
		}
		request.Confirm = ""
		p, e = store.CorrectPending(ctx, owner, preset, request)
		if e != nil {
			t.Fatal(e)
		}
		request.Confirm = p.Proof
		applied, e := store.CorrectPending(ctx, owner, preset, request)
		if e != nil || !applied.Applied {
			t.Fatalf("move failed: %+v %v", applied, e)
		}
		if b, e := os.ReadFile(peerPath); e != nil || !bytes.Equal(b, peerBody) {
			t.Fatalf("peer changed: %v", e)
		}
		if b, e := os.ReadFile(to); e != nil || !bytes.Equal(b, body) {
			t.Fatalf("target changed: %v", e)
		}
		exec(`DELETE FROM fork_iphone_source_snapshot WHERE "sourceId"=$1`, peer)
		exec(`DELETE FROM asset WHERE id IN ($1,$2,$3)`, asset, peer, peerBackup)
		if e = os.Remove(peerSnapshot); e != nil {
			t.Fatal(e)
		}
		if e = os.Remove(to); e != nil {
			t.Fatal(e)
		}
		if e = os.Remove(peerPath); e != nil {
			t.Fatal(e)
		}
	})
	for _, action := range []string{"directory", "prefix"} {
		from, to := filepath.Join(inbox, prefix+screenshot), filepath.Join(target, prefix+screenshot)
		if action == "prefix" {
			from = filepath.Join(target, screenshot)
		}
		add(asset, from)
		match := action == "directory"
		checksum, sig := prior[:], "stale"
		if match {
			checksum, sig = digest[:], signature(from)
		}
		exec(`INSERT INTO fork_iphone_image_fingerprint VALUES($1,$2,'fixture',$3,'jpeg')`, asset, checksum, sig)
		request := domain.PendingCorrection{AssetID: asset, Action: action}
		reject := func(user string, c domain.PendingCorrection) {
			t.Helper()
			plan, e := store.CorrectPending(ctx, user, preset, c)
			if !errors.Is(e, errPendingCorrection) || plan != (domain.PendingPlan{}) {
				t.Fatalf("unsafe correction: %+v, %v", plan, e)
			}
		}
		preview := func() domain.PendingPlan {
			t.Helper()
			plan, e := store.CorrectPending(ctx, owner, preset, request)
			if e != nil || plan.From != from || plan.To != to || len(plan.Proof) != 64 || plan.Applied {
				t.Fatalf("%s preview: %+v %v", action, plan, e)
			}
			check(from, match)
			if _, err := os.Stat(to); !os.IsNotExist(err) {
				t.Fatalf("preview created destination: %v", err)
			}
			return plan
		}
		reject(other, request)
		valid := receipt(asset, from)
		exec(`DELETE FROM asset_metadata WHERE "assetId"=$1`, asset)
		reject(owner, request)
		exec(`INSERT INTO asset_metadata("assetId",key,value) VALUES($1,'fork.timeline-date-freeze',$2)`, asset, valid)
		for _, invalid := range []struct{ field, value string }{
			{"{version}", "2"},
			{"{phase}", `"prepared"`},
			{"{phase}", `"locked"`},
			{"{plan,afterChecksum}", `"` + hex.EncodeToString(prior[:]) + `"`},
			{"{plan,stage}", `"/elsewhere/.immich-timeline-a123.jpg"`},
		} {
			exec(`UPDATE asset_metadata SET value=jsonb_set($2::jsonb,$3::text::text[],$4::jsonb) WHERE "assetId"=$1`, asset, valid, invalid.field, invalid.value)
			reject(owner, request)
		}
		exec(`UPDATE asset_metadata SET value=$2 WHERE "assetId"=$1`, asset, valid)
		exec(`UPDATE asset SET status='trashed' WHERE id=$1`, asset)
		seedIndex(asset, from)
		reject(owner, request)
		exec(`UPDATE asset SET status='active' WHERE id=$1`, asset)
		exec(`UPDATE asset SET checksum='bad' WHERE id=$1`, asset)
		seedIndex(asset, from)
		reject(owner, request)
		sum := sha1.Sum([]byte("path:" + from))
		exec(`UPDATE asset SET checksum=$2 WHERE id=$1`, asset, sum[:])
		seedIndex(asset, from)
		exec(`INSERT INTO fork_iphone_source_snapshot VALUES ($1,$2,$3,'fixture')`, asset, digest[:], from)
		reject(owner, request)
		exec(`DELETE FROM fork_iphone_source_snapshot`)
		exec(`UPDATE fork_content_index SET status='changed' WHERE "assetId"=$1`, asset)
		reject(owner, request)
		seedIndex(asset, from)
		exec(`INSERT INTO fork_asset_version VALUES($1)`, asset)
		reject(owner, request)
		exec(`DELETE FROM fork_asset_version`)
		exec(`UPDATE library SET "ownerId"=$1`, other)
		reject(owner, request)
		exec(`UPDATE library SET "ownerId"=$1`, owner)
		plan := preview()
		old := request
		old.Confirm = plan.Proof
		exec(`UPDATE asset SET "updateId"=gen_random_uuid() WHERE id=$1`, asset)
		reject(owner, old)
		seedIndex(asset, from)
		exec(`INSERT INTO asset_file VALUES($1,'sidecar')`, asset)
		reject(owner, request)
		exec(`DELETE FROM asset_file`)
		exec(`UPDATE library SET "exclusionPatterns"=ARRAY['**/game_test/**']`)
		reject(owner, request)
		exec(`UPDATE library SET "exclusionPatterns"='{}'`)
		exec(`INSERT INTO user_metadata VALUES ($1,$2,'{}')`, owner, sharePrefix+preset)
		reject(owner, request)
		exec(`DELETE FROM user_metadata`)
		write(to)
		reject(owner, request)
		if err = os.Remove(to); err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE fork_content_catalog SET ready=$1`, action == "directory")
		before, wasReady := catalog()
		plan = preview()
		apply := request
		apply.Confirm = plan.Proof
		exec(`UPDATE fork_content_index SET "fileSHA256"=$2 WHERE "assetId"=$1`, asset, make([]byte, 32))
		reject(owner, request)
		reject(owner, apply)
		exec(`UPDATE fork_content_index SET "fileSHA256"=$2 WHERE "assetId"=$1`, asset, full[:])
		exec(`INSERT INTO user_metadata VALUES($1,$2,'{}')`, owner, sharePrefix+sibling)
		reject(owner, apply)
		check(from, match)
		exec(`DELETE FROM user_metadata`)
		applied, e := store.CorrectPending(ctx, owner, preset, apply)
		plan.Applied = true
		if e != nil || applied != plan {
			t.Fatalf("apply %s: %+v %v", action, applied, e)
		}
		reject(owner, apply)
		check(to, match)
		if generation, ready := catalog(); generation != before+1 || ready != wasReady {
			t.Fatalf("unexpected catalog generation or readiness: %d %v", generation, ready)
		}
		if _, e = os.Stat(from); !os.IsNotExist(e) {
			t.Fatalf("old source still present: %v", e)
		}
		if err = os.Remove(to); err != nil {
			t.Fatal(err)
		}
		exec(`DELETE FROM asset WHERE id=$1`, asset)
	}

	// 来源快照必须保留，索引继续指向快照；任何摘要变化都不得移动外部文件。
	{
		from := filepath.Join(inbox, prefix+screenshot)
		to := filepath.Join(target, prefix+screenshot)
		snapshot := filepath.Join(root, "snapshot.jpg")
		add(asset, from)
		write(snapshot)
		exec(`INSERT INTO fork_iphone_source_snapshot VALUES ($1,$2,$3,'immutable-fixture')`, asset, digest[:], snapshot)
		exec(`UPDATE fork_content_index SET signature=jsonb_set(signature::jsonb,'{path}',to_jsonb($2::text))::text WHERE "assetId"=$1`, asset, snapshot)
		request := domain.PendingCorrection{AssetID: asset, Action: "directory"}
		plan, e := store.CorrectPending(ctx, owner, preset, request)
		if e != nil || plan.From != from || plan.To != to {
			t.Fatalf("snapshot preview: %+v %v", plan, e)
		}
		request.Confirm = plan.Proof
		exec(`UPDATE fork_iphone_source_snapshot SET signature='changed' WHERE "sourceId"=$1`, asset)
		if _, e = store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("changed snapshot record accepted: %v", e)
		}
		exec(`UPDATE fork_iphone_source_snapshot SET signature='immutable-fixture' WHERE "sourceId"=$1`, asset)
		if e = os.WriteFile(snapshot, []byte("changed"), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e = store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("changed snapshot accepted: %v", e)
		}
		write(snapshot)
		plan, e = store.CorrectPending(ctx, owner, preset, domain.PendingCorrection{AssetID: asset, Action: "directory"})
		if e != nil {
			t.Fatalf("snapshot second preview: %v", e)
		}
		request.Confirm = plan.Proof
		if result, e := store.CorrectPending(ctx, owner, preset, request); e != nil || !result.Applied {
			t.Fatalf("snapshot apply: %+v %v", result, e)
		}
		var preserved bool
		err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset a JOIN fork_content_index i ON i."assetId"=a.id JOIN fork_iphone_source_snapshot s ON s."sourceId"=a.id WHERE a.id=$1 AND a."originalPath"=$2 AND i.status='ready' AND i.signature::jsonb->>'path'=$3 AND i."fileSHA256"=$4 AND s.path=$3 AND s.checksum=$5)`, asset, to, snapshot, full[:], digest[:]).Scan(&preserved)
		if err != nil || !preserved {
			t.Fatalf("snapshot index lost: %v", err)
		}
		if data, e := os.ReadFile(snapshot); e != nil || !bytes.Equal(data, body) {
			t.Fatalf("snapshot changed: %v", e)
		}
		if _, e := os.Stat(from); !os.IsNotExist(e) {
			t.Fatalf("source not moved: %v", e)
		}
		if e = os.Remove(to); e != nil {
			t.Fatal(e)
		}
		exec(`DELETE FROM fork_iphone_source_snapshot WHERE "sourceId"=$1`, asset)
		exec(`DELETE FROM asset WHERE id=$1`, asset)
	}

	// iPhone 备份引用随源路径变化，引用身份与快照索引必须同时保留。
	{
		from := filepath.Join(inbox, prefix+screenshot)
		to := filepath.Join(target, prefix+screenshot)
		snapshot := filepath.Join(root, "linked-snapshot.jpg")
		add(asset, from)
		add(sibling, from)
		seedIndex(asset, from)
		write(snapshot)
		locked, _ := json.Marshal(map[string]any{"version": 1, "phase": "locked", "date": map[string]any{"instant": "2025-01-01T00:00:00Z"}, "previous": map[string]any{"contentChecksum": hex.EncodeToString(digest[:])}})
		exec(`UPDATE asset_metadata SET value=$2 WHERE "assetId" IN ($1,$3)`, asset, locked, sibling)
		exec(`INSERT INTO fork_asset_task_status VALUES($1,'timeline-date-freeze','completed','TIMELINE_DISPLAY_DATE/TIMELINE_METADATA_WARNING'),($2,'timeline-date-freeze','completed','TIMELINE_DISPLAY_DATE/TIMELINE_METADATA_WARNING')`, asset, sibling)
		exec(`INSERT INTO fork_iphone_source_snapshot VALUES ($1,$2,$3,'immutable-fixture')`, asset, digest[:], snapshot)
		exec(`UPDATE fork_content_index SET signature=jsonb_set(signature::jsonb,'{path}',to_jsonb($3::text))::text WHERE "assetId" IN ($1,$2)`, asset, sibling, snapshot)
		exec(`UPDATE asset SET "backupSourceId"=$1,"backupChecksum"=$3,"backupMetadata"='fixture'::bytea,"backupOriginalPath"='/original/backup.jpg' WHERE id=$2`, asset, sibling, prior[:])
		childFull := sha256.Sum256([]byte("reconstructed backup"))
		exec(`UPDATE fork_content_index SET "fileSHA1"=$2,"fileSHA256"=$3 WHERE "assetId"=$1`, sibling, prior[:], childFull[:])
		exec(`UPDATE fork_content_index i SET signature=jsonb_set(i.signature::jsonb,'{updateId}',to_jsonb(a."updateId"::text))::text FROM asset a WHERE a.id=$1 AND i."assetId"=a.id`, sibling)
		exec(`CREATE OR REPLACE FUNCTION public.fork_iphone_reference_state()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
    DECLARE
      refresh_proof jsonb;
    BEGIN
      refresh_proof := NULLIF(current_setting('immich.fork_iphone_reference_refresh', true), '')::jsonb;
      -- 只有应用逐字节复原过、绑定当前源及新校验和且已保存底稿的版本才能原子换底稿。
      -- 其余版本保留旧 pin；存在旧底稿时仍能提供完整原文件，不会短暂清空 clientChecksum。
      WITH proposed AS (
        SELECT v.id, CASE WHEN refresh_proof->>'sourceId' = NEW.id::text
          AND refresh_proof->>'checksum' = encode(NEW."contentChecksum", 'hex')
          AND (refresh_proof->'versions') ? v.id::text
          AND v."ownerId" = NEW."ownerId" AND v."libraryId" IS NOT DISTINCT FROM NEW."libraryId"
          AND EXISTS (SELECT 1 FROM fork_iphone_source_snapshot s
            WHERE s."sourceId" = NEW.id AND s.checksum = NEW."contentChecksum")
          THEN NEW."contentChecksum" ELSE v."contentChecksum" END AS pin
        FROM asset v WHERE v."backupSourceId" = NEW.id
      )
      UPDATE asset AS version SET
        "backupSourceId" = CASE WHEN version."ownerId" = NEW."ownerId" AND version."libraryId" IS NOT DISTINCT FROM NEW."libraryId" THEN NEW.id ELSE NULL END,
        "originalPath" = NEW."originalPath",
        "contentChecksum" = proposed.pin,
        "isOffline" = NEW."isOffline" OR NEW."deletedAt" IS NOT NULL OR NEW."contentChecksum" IS NULL
          OR (proposed.pin IS DISTINCT FROM NEW."contentChecksum" AND NOT EXISTS (
            SELECT 1 FROM fork_iphone_source_snapshot s WHERE s."sourceId" = NEW.id AND s.checksum = proposed.pin))
          OR version."ownerId" <> NEW."ownerId" OR version."libraryId" IS DISTINCT FROM NEW."libraryId",
        "updatedAt" = clock_timestamp()
      FROM proposed WHERE version.id = proposed.id;
      RETURN NULL;
    END
  $function$
`)
		exec(`CREATE TRIGGER fixture_reference_move AFTER UPDATE OF "originalPath" ON asset FOR EACH ROW WHEN (OLD."originalPath" IS DISTINCT FROM NEW."originalPath") EXECUTE FUNCTION fork_iphone_reference_state();`)
		request := domain.PendingCorrection{AssetID: asset, Action: "directory"}
		exec(`INSERT INTO fork_iphone_image_fingerprint VALUES($1,$2,'fixture','fixture','jpeg')`, sibling, digest[:])
		if _, e := store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("linked fingerprint accepted: %v", e)
		}
		exec(`DELETE FROM fork_iphone_image_fingerprint WHERE "assetId"=$1`, sibling)
		plan, e := store.CorrectPending(ctx, owner, preset, request)
		if e != nil {
			t.Fatalf("linked preview: %v", e)
		}
		request.Confirm = plan.Proof
		exec(`UPDATE asset SET "backupChecksum"='changed'::bytea WHERE id=$1`, sibling)
		if _, e = store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("changed reference accepted: %v", e)
		}
		exec(`UPDATE asset SET "backupChecksum"=$2 WHERE id=$1`, sibling, prior[:])
		exec(`UPDATE fork_content_index i SET signature=jsonb_set(i.signature::jsonb,'{updateId}',to_jsonb(a."updateId"::text))::text FROM asset a WHERE a.id=$1 AND i."assetId"=a.id`, sibling)
		plan, e = store.CorrectPending(ctx, owner, preset, domain.PendingCorrection{AssetID: asset, Action: "directory"})
		if e != nil {
			t.Fatalf("linked second preview: %v", e)
		}
		request.Confirm = plan.Proof
		if result, e := store.CorrectPending(ctx, owner, preset, request); e != nil || !result.Applied {
			t.Fatalf("linked apply: %+v %v", result, e)
		}
		var ok bool
		err = pool.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(a."originalPath"=$3 AND i.status='ready' AND i.signature::jsonb->>'path'=$4) FROM asset a JOIN fork_content_index i ON i."assetId"=a.id WHERE a.id IN ($1,$2)`, asset, sibling, to, snapshot).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("linked path or index lost: %v", err)
		}
		err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset WHERE id=$1 AND "backupSourceId"=$2 AND "backupChecksum"=$3 AND "backupOriginalPath"='/original/backup.jpg')`, sibling, asset, prior[:]).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("backup identity lost: %v", err)
		}
		err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM fork_content_index i JOIN fork_content_index source ON source."assetId"=$4 WHERE i."assetId"=$1 AND i.status='ready' AND i."fileSHA1"=$2 AND i."fileSHA256"=$3 AND i.signature::jsonb->>'file'=source.signature::jsonb->>'file')`, sibling, prior[:], childFull[:], asset).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("backup digest changed: %v", err)
		}
		if data, e := os.ReadFile(snapshot); e != nil || !bytes.Equal(data, body) {
			t.Fatalf("snapshot changed: %v", e)
		}
		if e = os.Remove(to); e != nil {
			t.Fatal(e)
		}
		exec(`DROP TRIGGER fixture_reference_move ON asset; DROP FUNCTION fork_iphone_reference_state();`)
		exec(`DELETE FROM fork_asset_task_status WHERE "assetId" IN ($1,$2)`, asset, sibling)
		exec(`DELETE FROM fork_iphone_source_snapshot WHERE "sourceId"=$1`, asset)
		exec(`DELETE FROM asset WHERE id IN ($1,$2)`, asset, sibling)
	}

	// 新目录必须真实存在且位于同库已有内容的非根目录下。
	{
		from := filepath.Join(inbox, prefix+screenshot)
		add(asset, from)
		emptyRootChild := filepath.Join(root, "root-child")
		if err = os.Mkdir(emptyRootChild, 0700); err != nil {
			t.Fatal(err)
		}
		makeRule := func(dir string) []byte {
			raw, e := json.Marshal(map[string]any{"directory": map[string]any{"path": dir, "recursive": true}, "fileName": map[string]any{"operator": "startsWith", "values": []string{prefix}}, "mediaType": "image"})
			if e != nil {
				t.Fatal(e)
			}
			return raw
		}
		exec(`UPDATE fork_search_preset SET conditions=$2 WHERE id=$1`, preset, makeRule(emptyRootChild))
		request := domain.PendingCorrection{AssetID: asset, Action: "directory"}
		if _, e := store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("empty root child accepted: %v", e)
		}
		newDir := filepath.Join(target, "new-game")
		exec(`UPDATE fork_search_preset SET conditions=$2 WHERE id=$1`, preset, makeRule(newDir))
		if _, e := store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
			t.Fatalf("missing directory accepted: %v", e)
		}
		if err = os.Mkdir(newDir, 0700); err != nil {
			t.Fatal(err)
		}
		plan, e := store.CorrectPending(ctx, owner, preset, request)
		if e != nil || plan.To != filepath.Join(newDir, prefix+screenshot) {
			t.Fatalf("empty child preview: %+v %v", plan, e)
		}
		request.Confirm = plan.Proof
		if result, e := store.CorrectPending(ctx, owner, preset, request); e != nil || !result.Applied {
			t.Fatalf("empty child apply: %+v %v", result, e)
		}
		if data, e := os.ReadFile(plan.To); e != nil || !bytes.Equal(data, body) {
			t.Fatalf("new directory content: %v", e)
		}
		if err = os.Remove(plan.To); err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE fork_search_preset SET conditions=$2 WHERE id=$1`, preset, rule)
		exec(`DELETE FROM asset WHERE id=$1`, asset)
	}

	// 已有 EXIF 的照片无需伪造日期回执；堆栈和普通相簿的关联以资产 ID 保持。
	from := filepath.Join(inbox, prefix+screenshot)
	to := filepath.Join(target, prefix+screenshot)
	add(asset, from)
	exec(`DELETE FROM asset_metadata WHERE "assetId"=$1`, asset)
	exec(`INSERT INTO fork_asset_task_status VALUES($1,'timeline-date-freeze','skipped','TIMELINE_EXIF_PRESENT')`, asset)
	exec(`UPDATE asset SET "stackId"=$2 WHERE id=$1`, asset, sibling)
	seedIndex(asset, from)
	exec(`INSERT INTO album_asset VALUES($1)`, asset)
	request := domain.PendingCorrection{AssetID: asset, Action: "directory"}
	plan, e := store.CorrectPending(ctx, owner, preset, request)
	if e != nil || plan.From != from || plan.To != to {
		t.Fatalf("existing EXIF preview: %+v %v", plan, e)
	}
	request.Confirm = plan.Proof
	exec(`UPDATE fork_asset_task_status SET status='running' WHERE "assetId"=$1`, asset)
	if _, e = store.CorrectPending(ctx, owner, preset, request); !errors.Is(e, errPendingCorrection) {
		t.Fatalf("running timeline task accepted: %v", e)
	}
	exec(`UPDATE fork_asset_task_status SET status='skipped' WHERE "assetId"=$1`, asset)
	applied, e := store.CorrectPending(ctx, owner, preset, request)
	if e != nil || !applied.Applied {
		t.Fatalf("existing EXIF apply: %+v %v", applied, e)
	}
	var preserved bool
	err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset a JOIN album_asset aa ON aa."assetId"=a.id
 WHERE a.id=$1 AND a."originalPath"=$2 AND a."stackId"=$3)
 AND NOT EXISTS(SELECT FROM asset_metadata WHERE "assetId"=$1 AND key='fork.timeline-date-freeze')`, asset, to, sibling).Scan(&preserved)
	if err != nil || !preserved {
		t.Fatalf("asset links or timeline receipt changed: %v", err)
	}
	if err = os.Remove(to); err != nil {
		t.Fatal(err)
	}
	exec(`DELETE FROM album_asset`)
	exec(`DELETE FROM fork_asset_task_status`)
	exec(`DELETE FROM asset WHERE id=$1`, asset)

	// /dev 与 /dev/shm 是不同挂载，仍在同一个测试库根目录下。
	t.Run("cross-mount transaction", func(t *testing.T) {
		left, e := os.MkdirTemp("/dev", "pending-db-left-")
		if e != nil {
			t.Skip("no writable /dev")
		}
		defer os.RemoveAll(left)
		right, e := os.MkdirTemp("/dev/shm", "pending-db-right-")
		if e != nil {
			t.Skip("no writable /dev/shm")
		}
		defer os.RemoveAll(right)
		const reference = "08000000-0000-4000-8000-000000000008"
		crossRule, _ := json.Marshal(map[string]any{"directory": map[string]any{"path": right, "recursive": true}, "mediaType": "image"})
		exec(`UPDATE library SET "importPaths"=$1 WHERE id=$2`, []string{"/dev"}, library)
		exec(`UPDATE fork_search_preset SET conditions=$2 WHERE id=$1`, preset, crossRule)
		crossFrom, crossTo := filepath.Join(left, screenshot), filepath.Join(right, screenshot)
		add(reference, filepath.Join(right, "reference.jpg"))
		add(asset, crossFrom)
		exec(`UPDATE asset SET "originalFileName"='camera-original.jpg' WHERE id=$1`, asset)
		seedIndex(asset, crossFrom)
		cmd := domain.PendingCorrection{AssetID: asset, Action: "directory"}
		preview, e := store.CorrectPending(ctx, owner, preset, cmd)
		if e != nil || preview.From != crossFrom || preview.To != crossTo {
			t.Fatalf("cross preview: %+v %v", preview, e)
		}
		cmd.Confirm = preview.Proof
		result, e := store.CorrectPending(ctx, owner, preset, cmd)
		if e != nil || !result.Applied {
			t.Fatalf("cross apply: %+v %v", result, e)
		}
		var valid bool
		e = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset a JOIN fork_content_index i ON i."assetId"=a.id
 WHERE a.id=$1 AND a."originalPath"=$2 AND a."originalFileName"='camera-original.jpg' AND i.status='ready' AND i.signature::jsonb->>'path'=$2
 AND i."fileSHA1"=$3 AND i."fileSHA256"=$4) AND NOT EXISTS(SELECT FROM user_metadata WHERE key=$5)`, asset, crossTo, digest[:], full[:], "fork-pending-correction:"+asset).Scan(&valid)
		if e != nil || !valid {
			t.Fatalf("cross transaction state: %v", e)
		}
		if b, e := os.ReadFile(crossTo); e != nil || !bytes.Equal(b, body) {
			t.Fatalf("cross destination: %v", e)
		}
		if _, e := os.Stat(crossFrom); !os.IsNotExist(e) {
			t.Fatalf("cross source remains: %v", e)
		}
		exec(`DELETE FROM asset WHERE id=$1`, asset)
		if e = os.Remove(crossTo); e != nil {
			t.Fatal(e)
		}
		add(asset, crossFrom)
		exec(`CREATE FUNCTION reject_cross_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'commit rejected'; END; $$;
 CREATE CONSTRAINT TRIGGER reject_cross_commit AFTER UPDATE ON asset DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_cross_commit()`)
		cmd.Confirm = ""
		preview, e = store.CorrectPending(ctx, owner, preset, cmd)
		if e != nil {
			t.Fatal(e)
		}
		cmd.Confirm = preview.Proof
		if _, e = store.CorrectPending(ctx, owner, preset, cmd); !errors.Is(e, errPendingRecovery) {
			t.Fatalf("cross commit failure: %v", e)
		}
		var journal []byte
		var dbPath string
		e = pool.QueryRow(ctx, `SELECT a."originalPath",m.value FROM asset a JOIN user_metadata m ON m."userId"=a."ownerId" WHERE a.id=$1 AND m.key=$2`, asset, "fork-pending-correction:"+asset).Scan(&dbPath, &journal)
		var recovery pendingFile
		if e != nil || json.Unmarshal(journal, &recovery) != nil || dbPath != crossFrom || recovery.To != crossTo || recovery.TransferStage != storage.PendingTransferPath(crossFrom, crossTo) {
			t.Fatalf("cross recovery record: %v", e)
		}
		if b, e := os.ReadFile(crossTo); e != nil || !bytes.Equal(b, body) {
			t.Fatalf("cross recovery copy: %v", e)
		}
		if _, e := os.Stat(crossFrom); !os.IsNotExist(e) {
			t.Fatalf("unexpected cross source: %v", e)
		}
		exec(`DROP TRIGGER reject_cross_commit ON asset; DROP FUNCTION reject_cross_commit()`)
		exec(`DELETE FROM user_metadata WHERE "userId"=$1 AND key=$2`, owner, "fork-pending-correction:"+asset)
		exec(`DELETE FROM asset WHERE id=$1 OR id=$2`, asset, reference)
		exec(`UPDATE library SET "importPaths"=$1 WHERE id=$2`, []string{root}, library)
		exec(`UPDATE fork_search_preset SET conditions=$2 WHERE id=$1`, preset, rule)
	})

	for _, reason := range []string{"TIMELINE_DISPLAY_DATE/TIMELINE_EXIF_PROTECTED", "TIMELINE_DISPLAY_DATE/TIMELINE_METADATA_WARNING", "TIMELINE_DATABASE_DATE"} {
		t.Run("locked timeline receipt "+reason, func(t *testing.T) {
			lockedFrom := filepath.Join(inbox, prefix+"locked.jpg")
			lockedTo := filepath.Join(target, prefix+"locked.jpg")
			add(asset, lockedFrom)
			locked, _ := json.Marshal(map[string]any{"version": 1, "phase": "locked", "date": map[string]any{"instant": "2025-01-01T00:00:00Z"}, "previous": map[string]any{"contentChecksum": hex.EncodeToString(digest[:])}})
			exec(`UPDATE asset_metadata SET value=$2 WHERE "assetId"=$1`, asset, locked)
			exec(`INSERT INTO fork_asset_task_status VALUES($1,'timeline-date-freeze','completed',$2)`, asset, reason)
			cmd := domain.PendingCorrection{AssetID: asset, Action: "directory"}
			preview, e := store.CorrectPending(ctx, owner, preset, cmd)
			if e != nil || preview.From != lockedFrom || preview.To != lockedTo {
				t.Fatalf("locked preview: %+v %v", preview, e)
			}
			cmd.Confirm = preview.Proof
			for _, invalid := range []string{
				`{"plan":{}}`, `{"verifiedShared":{}}`, `{"phase":"prepared"}`,
				`{"previous":{"contentChecksum":"bad"}}`, `{"date":{"instant":"2025-01-02T00:00:00Z"}}`,
			} {
				exec(`UPDATE asset_metadata SET value=$2::jsonb || $3::jsonb WHERE "assetId"=$1`, asset, locked, invalid)
				if _, e = store.CorrectPending(ctx, owner, preset, cmd); !errors.Is(e, errPendingCorrection) {
					t.Fatalf("unsafe locked receipt accepted: %s %v", invalid, e)
				}
			}
			exec(`UPDATE asset_metadata SET value=$2 WHERE "assetId"=$1`, asset, locked)
			exec(`UPDATE fork_asset_task_status SET status='running' WHERE "assetId"=$1`, asset)
			if _, e = store.CorrectPending(ctx, owner, preset, cmd); !errors.Is(e, errPendingCorrection) {
				t.Fatalf("running timeline task accepted: %v", e)
			}
			exec(`UPDATE fork_asset_task_status SET status='completed' WHERE "assetId"=$1`, asset)
			result, e := store.CorrectPending(ctx, owner, preset, cmd)
			if e != nil || !result.Applied {
				t.Fatalf("locked apply: %+v %v", result, e)
			}
			var valid bool
			e = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset a JOIN asset_metadata m ON m."assetId"=a.id JOIN fork_content_index i ON i."assetId"=a.id
 WHERE a.id=$1 AND a."originalPath"=$2 AND m.key='fork.timeline-date-freeze' AND m.value=$3::jsonb
 AND i.status='ready' AND i.signature::jsonb->>'path'=$2 AND i."fileSHA1"=$4 AND i."fileSHA256"=$5)
 AND NOT EXISTS(SELECT FROM user_metadata WHERE key=$6)`, asset, lockedTo, locked, digest[:], full[:], "fork-pending-correction:"+asset).Scan(&valid)
			if e != nil || !valid {
				t.Fatalf("locked receipt or index changed: %v", e)
			}
			if b, e := os.ReadFile(lockedTo); e != nil || !bytes.Equal(b, body) {
				t.Fatalf("locked destination: %v", e)
			}
			if _, e := os.Stat(lockedFrom); !os.IsNotExist(e) {
				t.Fatalf("locked source remains: %v", e)
			}
			exec(`DELETE FROM fork_asset_task_status WHERE "assetId"=$1`, asset)
			exec(`DELETE FROM asset WHERE id=$1`, asset)
			if e = os.Remove(lockedTo); e != nil {
				t.Fatal(e)
			}
		})
	}

	// 文件系统写入成功后再拒绝 SQL 提交，保留恢复依据且绝不报告成功。
	from = filepath.Join(target, screenshot)
	add(asset, from)
	originalReceipt := receipt(asset, from)
	exec(`CREATE FUNCTION reject_correction() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'commit rejected'; END; $$;
 CREATE CONSTRAINT TRIGGER reject_correction AFTER UPDATE ON asset DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_correction()`)
	c := domain.PendingCorrection{AssetID: asset, Action: "prefix"}
	plan, e = store.CorrectPending(ctx, owner, preset, c)
	if e != nil {
		t.Fatal(e)
	}
	c.Confirm = plan.Proof
	before, wasReady := catalog()
	applied, e = store.CorrectPending(ctx, owner, preset, c)
	if !errors.Is(e, errPendingRecovery) || applied.Applied {
		t.Fatalf("failed commit must require recovery: %+v %v", applied, e)
	}
	var original string
	var journal []byte
	e = pool.QueryRow(ctx, `SELECT a."originalPath",m.value FROM asset a JOIN user_metadata m ON m."userId"=a."ownerId" WHERE a.id=$1 AND m.key=$2`, asset, "fork-pending-correction:"+asset).Scan(&original, &journal)
	var record pendingFile
	if e != nil || original != from || json.Unmarshal(journal, &record) != nil || record.PendingPlan != plan || record.Library != library || !bytes.Equal(record.Checksum, digest[:]) {
		t.Fatalf("missing rollback evidence: %v", e)
	}
	if data, e := os.ReadFile(plan.To); e != nil || !bytes.Equal(data, body) {
		t.Fatalf("missing destination after commit rejection: %v", e)
	}
	if generation, ready := catalog(); generation != before || ready != wasReady {
		t.Fatalf("catalog changes survived rollback: %d %v", generation, ready)
	}
	var unchanged bool
	if e = pool.QueryRow(ctx, `SELECT value=$2 FROM asset_metadata WHERE "assetId"=$1 AND key='fork.timeline-date-freeze'`, asset, originalReceipt).Scan(&unchanged); e != nil || !unchanged {
		t.Fatalf("timeline change survived rollback: %v", e)
	}
}
