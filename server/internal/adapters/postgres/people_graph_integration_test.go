package postgres

import (
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPeopleGraphTail(t *testing.T) {
	if os.Getenv("UNIMICH_BROWSE_TEST") != "isolated" {
		t.Skip("isolated postgres only")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=browse_test pool_max_conns=1")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE SCHEMA graphtest; SET search_path=graphtest;
 CREATE FUNCTION immich_uuid_v7(timestamptz) RETURNS uuid LANGUAGE sql AS 'SELECT md5(1::text)::uuid';
 CREATE TABLE "user"(id uuid,"deletedAt" timestamp);
 CREATE TABLE user_metadata("userId" uuid,key text,value jsonb,"updateId" uuid default gen_random_uuid());
 CREATE TABLE person("ownerId" uuid,"personGroupId" uuid,"isHidden" bool,"updateId" uuid);
 INSERT INTO "user" VALUES ('00000000-0000-4000-8000-000000000001',null);
 INSERT INTO person SELECT id,gen_random_uuid(),false,null FROM "user",generate_series(1,3);
 `)
	const owner = "00000000-0000-4000-8000-000000000001"
	root := t.TempDir()
	files := storage.NewFramingIndex(root)
	jobs := map[string]*graphJob{}
	s := &MediaStore{pool: pool}
	run := func() {
		t.Helper()
		if err := s.graphTail(ctx, files, jobs); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if v, err := s.PeopleGraph(ctx, owner); err != nil || v == nil || len(jobs) != 0 {
		t.Fatal("unbound", err)
	}
	exec(`INSERT INTO user_metadata SELECT "ownerId",'fork-browse:people-graph',jsonb_build_object('self',"personGroupId"),gen_random_uuid() FROM person LIMIT 1`)
	if v, err := s.PeopleGraph(ctx, owner); err != nil || v != nil {
		t.Fatal("pending", err)
	}
	if err := os.WriteFile(filepath.Join(root, "current.sqlite"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	s.Portraits = func(string) (map[string]ports.PortraitFeature, error) { return nil, errors.New("pending") }
	run()
	if jobs[owner] == nil || jobs[owner].state != nil || jobs[owner].failures != 0 {
		t.Fatal("graph ran before portrait stage")
	}
	s.Portraits = func(string) (map[string]ports.PortraitFeature, error) { return nil, nil }
	exec(`CREATE TABLE asset(id uuid,"ownerId" uuid,"fileCreatedAt" timestamptz,visibility text,status text,"deletedAt" timestamp,"isOffline" bool,type text,"updateId" uuid);
 CREATE TABLE asset_face("assetId" uuid,"personGroupId" uuid,"ownerId" uuid,"deletedAt" timestamp,"isVisible" bool,"assetVisibility" text,"assetDeletedAt" timestamp,"updateId" uuid);
 CREATE TABLE album(id uuid,"deletedAt" timestamp,"updateId" uuid);
 CREATE TABLE album_asset("albumId" uuid,"assetId" uuid,"updateId" uuid);
 CREATE TABLE album_user("albumId" uuid,"userId" uuid,"updateId" uuid);
 CREATE TABLE asset_audit(id uuid,"ownerId" uuid,"assetId" uuid);
 CREATE TABLE asset_face_audit(id uuid,"assetId" uuid);
 CREATE TABLE album_asset_audit(id uuid,"assetId" uuid);
 CREATE TABLE album_user_audit(id uuid,"userId" uuid,"albumId" uuid);
 CREATE TABLE person_audit(id uuid,"ownerId" uuid,"personGroupId" uuid);
 INSERT INTO asset SELECT gen_random_uuid(),id,now(),'timeline','active',null,false,'IMAGE',null FROM "user";
 INSERT INTO asset_face SELECT a.id,p."personGroupId",p."ownerId",null,true,'timeline',null,null FROM asset a,person p LIMIT 2;`)
	exec(`UPDATE user_metadata SET value=jsonb_build_object('self',(SELECT "personGroupId" FROM asset_face LIMIT 1))`)
	run()
	check := func(n int) {
		t.Helper()
		v, err := s.PeopleGraph(ctx, owner)
		if err != nil || v == nil || len(v) != n {
			t.Fatal(n, v, err)
		}
	}
	check(1)
	exec(`CREATE TABLE asset_exif("assetId" uuid,latitude float8,longitude float8);
 INSERT INTO asset SELECT gen_random_uuid(),id,now(),'timeline','active',null,false,'IMAGE',null FROM "user";INSERT INTO asset_exif SELECT id,31.0,121.0 FROM asset`)
	var a, b string
	if err := pool.QueryRow(ctx, "SELECT min(id::text),max(id::text) FROM asset").Scan(&a, &b); err != nil {
		t.Fatal(err)
	}
	samples := []domain.PeopleEdge{{Samples: []domain.PeopleSample{{Photo: a, Other: b}, {Photo: b, Other: a}}}}
	if err := s.graphPlaces(ctx, owner, samples); err != nil || samples[0].NearbyDays != 1 {
		t.Fatal(samples, err)
	}
	st := jobs[owner].state
	exec(`UPDATE user_metadata SET value=jsonb_build_object('self',(SELECT "personGroupId" FROM person WHERE "personGroupId"::text<>value->>'self' LIMIT 1)),"updateId"=gen_random_uuid()`)
	run()
	if jobs[owner].state != st {
		t.Fatal("rebound triggered rebuild")
	}
	check(1)
	// 服务重启时构图索引正在重建，仍能恢复已有关系。
	pending := func(string) (map[string]ports.PortraitFeature, error) { return nil, errors.New("pending") }
	jobs = map[string]*graphJob{}
	s = &MediaStore{pool: pool, Portraits: pending}
	run()
	check(1)
	jobs[owner].next = time.Time{}
	run()
	if jobs[owner].failures != 0 || !jobs[owner].next.IsZero() {
		t.Fatal("warm job bypassed portrait stage")
	}
	check(1)
	// 恢复时仍须先应用删除审计，不能把已删除照片的旧关系发布给客户端。
	jobs = map[string]*graphJob{}
	s = &MediaStore{pool: pool, Portraits: pending}
	exec(`INSERT INTO asset_audit SELECT 'ffffffff-ffff-ffff-ffff-ffffffffffff',"ownerId",id FROM asset;DELETE FROM asset;`)
	run()
	check(0)
	if jobs[owner].state == nil || len(jobs[owner].state.Photos) != 0 {
		t.Fatal("stale photo")
	}
	exec(`DELETE FROM user_metadata`)
	run()
	check(0)
	if len(jobs) > 0 {
		t.Fatal("still active")
	}
}
