package postgres

import (
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// 在临时表检查真实版本表达式和整批权限裁剪，隔离连接退出后自动清理。
func TestFramingVersions(t *testing.T) {
	if os.Getenv("UNIMICH_FRAMING_TEST") != "isolated" {
		t.Skip("requires isolated framing_test PostgreSQL")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=framing_test pool_max_conns=1")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := &MediaStore{pool: pool}
	id := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
	exec := func(query string) {
		t.Helper()
		if _, e := pool.Exec(ctx, query); e != nil {
			t.Fatal(e)
		}
	}
	exec(`CREATE TEMP TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,checksum bytea,"isEdited" bool DEFAULT false,
type text DEFAULT 'IMAGE',visibility text DEFAULT 'timeline',status text DEFAULT 'active',"deletedAt" timestamptz,"isOffline" bool DEFAULT false,"updatedAt" timestamptz);
CREATE TEMP TABLE asset_exif("assetId" uuid PRIMARY KEY,"fNumber" double precision,"exposureTime" varchar);
CREATE TEMP TABLE asset_file("assetId" uuid,type text,"isEdited" bool,"updateId" uuid);`)
	for i := 1; i <= 9; i++ {
		if _, err = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId",checksum) VALUES($1,$2,decode('ff','hex'))`, id(i), id(99)); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO asset_exif SELECT id,2.8,E' \t1/125\n\r' FROM asset`)
	exec(fmt.Sprintf(`INSERT INTO asset_file VALUES('%[1]s','preview',false,'%[2]s'),('%[1]s','preview',true,'%[3]s'),('%[1]s','thumbnail',false,'%[3]s');
UPDATE asset SET "ownerId"='%[4]s' WHERE id='%[5]s';
UPDATE asset SET type='VIDEO' WHERE id='%[6]s';
UPDATE asset SET visibility='archive' WHERE id='%[7]s';
UPDATE asset SET visibility='locked' WHERE id='%[8]s';
UPDATE asset SET "isOffline"=true WHERE id='%[9]s';
UPDATE asset SET "deletedAt"=now() WHERE id='%[10]s';
UPDATE asset SET status='trashed' WHERE id='%[11]s';`, id(1), id(30), id(31), id(98), id(3), id(4), id(5), id(6), id(7), id(8), id(9)))
	read := func() string {
		t.Helper()
		versions, err := s.FramingVersions(ctx, id(99), []string{id(1), id(2), id(3), id(4), id(5), id(6), id(7), id(8), id(9), id(10)})
		if err != nil || len(versions) != 2 || len(versions[id(1)]) != 32 || len(versions[id(2)]) != 32 || versions[id(1)] == versions[id(2)] {
			t.Fatalf("versions: %v %v", err, versions)
		}
		return versions[id(1)]
	}
	v := read()
	var want string
	if err = pool.QueryRow(ctx, `SELECT md5('ff:false:'||$1::text)`, id(30)).Scan(&want); err != nil || v != want {
		t.Fatalf("version mismatch %s %v", v, err)
	}
	exec(`UPDATE asset SET "updatedAt"=now()`)
	if read() != v {
		t.Fatal("time change invalidated feedback")
	}
	// 已有预览和旧反馈的照片丢失拍摄参数后应隐藏，仍保留无预览但有拍摄参数的照片。
	for _, exposure := range []struct{ aperture, shutter any }{
		{nil, "1/125"}, {0.0, "1/125"}, {2.8, nil}, {2.8, " "},
		{2.8, "0"}, {2.8, "1/0"}, {2.8, "unknown"},
	} {
		if _, err := pool.Exec(ctx, `UPDATE asset_exif SET "fNumber"=$1,"exposureTime"=$2 WHERE "assetId"=$3`, exposure.aperture, exposure.shutter, id(1)); err != nil {
			t.Fatal(err)
		}
		versions, err := s.FramingVersions(ctx, id(99), []string{id(1), id(2)})
		if err != nil || len(versions) != 1 || len(versions[id(2)]) != 32 {
			t.Fatalf("invalid exposure %v: %v %v", exposure, versions, err)
		}
	}
	exec(fmt.Sprintf(`DELETE FROM asset_exif WHERE "assetId"='%s'`, id(1)))
	if versions, err := s.FramingVersions(ctx, id(99), []string{id(1)}); err != nil || len(versions) != 0 {
		t.Fatalf("missing EXIF: %v %v", versions, err)
	}
	exec(fmt.Sprintf(`INSERT INTO asset_exif VALUES('%s',4,'0.008')`, id(1)))
	if read() != v {
		t.Fatal("restoring exposure invalidated feedback")
	}
	exec(`UPDATE asset_file SET "updateId"=gen_random_uuid()`)
	if read() == v {
		t.Fatal("preview version unchanged")
	}
	v = read()
	exec(`UPDATE asset SET "isEdited"=true`)
	if read() == v {
		t.Fatal("edited version unchanged")
	}
}
