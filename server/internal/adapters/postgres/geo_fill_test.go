package postgres

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// 仅在本机隔离 PG 容器的空库执行，使用公开表名以覆盖普通位置编辑的现有 sqlc 语句。
func TestGeoFillStore(t *testing.T) {
	if os.Getenv("UNIMICH_GEO_FILL_TEST") != "isolated" {
		t.Skip("requires isolated geo_fill_test PostgreSQL")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=geo_fill_test")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := &MediaStore{pool: pool, q: sqlcgen.New(pool)}
	id := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
	owner, other := id(9000), id(9001)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TYPE assets_status_enum AS ENUM ('active','trashed','deleted');
 CREATE TYPE asset_visibility_enum AS ENUM ('archive','timeline','hidden','locked');
 CREATE TABLE asset(id uuid PRIMARY KEY, checksum bytea, "backupChecksum" bytea, "contentChecksum" bytea, "ownerId" uuid, type varchar DEFAULT 'IMAGE', visibility asset_visibility_enum DEFAULT 'timeline',
 status assets_status_enum DEFAULT 'active', "deletedAt" timestamptz, "isOffline" bool DEFAULT false, "originalFileName" text DEFAULT 'test.jpg',
 "localDateTime" timestamptz DEFAULT '2001-01-01T07:00:00.123456Z', "updatedAt" timestamptz DEFAULT '2000-01-01T00:00:00Z',
 "fileCreatedAt" timestamptz DEFAULT '2000-12-31T23:00:00.123456Z',"fileModifiedAt" timestamptz,width int,height int,duration int);
 CREATE TABLE asset_exif("assetId" uuid PRIMARY KEY, make text, model text, iso int, "fNumber" float8, "focalLength" float8,
 "exposureTime" text, "dateTimeOriginal" timestamptz DEFAULT '2000-12-31T23:00:00.123456Z', "timeZone" varchar DEFAULT 'UTC+8',
 latitude float8, longitude float8, city varchar, state varchar, country varchar, "lockedProperties" varchar[], description text, rating int,
 "modifyDate" timestamptz,"fileSizeInByte" bigint,"exifImageHeight" integer,"exifImageWidth" integer,orientation varchar,
 "projectionType" varchar,"bitsPerSample" int,colorspace varchar,fps float8,"lensModel" varchar,"profileDescription" varchar,
 "livePhotoCID" varchar,"autoStackId" varchar,tags varchar[]);
 CREATE TABLE asset_audio("assetId" uuid PRIMARY KEY,bitrate int,"index" smallint,profile smallint,"codecName" text);
 CREATE TABLE asset_video("assetId" uuid PRIMARY KEY,bitrate bigint,"frameCount" int,"timeBase" int,"index" smallint,
 profile smallint,level smallint,"colorPrimaries" smallint,"colorTransfer" smallint,"colorMatrix" smallint,
 "dvProfile" smallint,"dvLevel" smallint,"dvBlSignalCompatibilityId" smallint,"codecName" text,
 "formatName" text,"formatLongName" text,"pixelFormat" text);
 CREATE TABLE asset_keyframe("assetId" uuid PRIMARY KEY,pts int[],"accDuration" int[],"ownDuration" int[],
 "totalDuration" int,"packetCount" int,"outputFrames" int);
 CREATE TABLE asset_metadata("assetId" uuid REFERENCES asset(id), key varchar, value jsonb NOT NULL, PRIMARY KEY ("assetId",key));
 CREATE TABLE album(id uuid, "deletedAt" timestamptz);
 CREATE TABLE album_user("albumId" uuid,"userId" uuid);
 CREATE TABLE album_asset("albumId" uuid,"assetId" uuid)`)
	defer pool.Exec(ctx, "DROP TABLE album,album_user,album_asset,asset_metadata,asset_exif,asset,asset_audio,asset_video,asset_keyframe; DROP TYPE assets_status_enum,asset_visibility_enum")
	seed := func(from, to int) {
		exec(`INSERT INTO asset(id,"ownerId") SELECT ('00000000-0000-4000-8000-'||lpad(i::text,12,'0'))::uuid,$1 FROM generate_series($2::int,$3::int) i`, owner, from, to)
		exec(`INSERT INTO asset_exif("assetId",make,model,iso) SELECT id,' Camera ',' A ',200 FROM asset ON CONFLICT DO NOTHING`)
	}
	seed(1, 19)
	exec(`UPDATE asset_exif SET iso=NULL,"fNumber"=2.8 WHERE "assetId"=$1`, id(1))
	exec(`UPDATE asset_exif SET city='Existing',"lockedProperties"='{description}' WHERE "assetId"=$1`, id(2))
	exec(`UPDATE asset_exif SET latitude=0,longitude=1,make='Other',iso=NULL WHERE "assetId"=ANY($1::uuid[])`, []string{id(3), id(15), id(16)})
	exec(`UPDATE asset_exif SET "dateTimeOriginal"='2000-12-31T22:00Z' WHERE "assetId"=$1`, id(15))
	exec(`UPDATE asset_exif SET "dateTimeOriginal"='2001-01-01T00:00Z' WHERE "assetId"=$1`, id(16))
	exec(`UPDATE asset_exif SET latitude=0,longitude=0 WHERE "assetId"=$1`, id(17))
	exec(`UPDATE asset_exif SET latitude=1,longitude=0 WHERE "assetId"=$1`, id(18))
	exec(`UPDATE asset SET status='trashed' WHERE id=$1`, id(19))
	exec(`UPDATE asset SET "deletedAt"=now() WHERE id=$1`, id(4))
	exec(`UPDATE asset SET visibility='locked' WHERE id=$1`, id(5))
	exec(`UPDATE asset SET "ownerId"=$1 WHERE id=$2`, other, id(6))
	exec(`UPDATE asset SET "isOffline"=true WHERE id=$1`, id(7))
	exec(`UPDATE asset SET type='VIDEO' WHERE id=$1`, id(8))
	exec(`UPDATE asset SET visibility='hidden' WHERE id=$1`, id(9))
	exec(`UPDATE asset SET visibility='archive' WHERE id=$1`, id(10))
	exec(`UPDATE asset_exif SET latitude=0 WHERE "assetId"=$1`, id(11))
	exec(`UPDATE asset_exif SET "dateTimeOriginal"=NULL WHERE "assetId"=$1`, id(12))
	exec(`UPDATE asset_exif SET iso=NULL WHERE "assetId"=$1`, id(13))
	exec(`UPDATE asset_exif SET "lockedProperties"='{latitude}' WHERE "assetId"=$1`, id(14))
	exec(`INSERT INTO album(id) VALUES ($1)`, id(8000))
	exec(`INSERT INTO album_asset VALUES ($1,$2)`, id(8000), id(1))

	list := func(q ports.GeoFillQuery, n int) ports.GeoFillPage {
		t.Helper()
		page, err := s.GeoFillList(ctx, owner, q)
		if err != nil || len(page.Items) != n {
			t.Fatalf("%s got %d want %d: %v", q.Mode, len(page.Items), n, err)
		}
		return page
	}
	isFault := func(err error, kind domain.FaultKind) {
		t.Helper()
		var f *domain.Fault
		if !errors.As(err, &f) || f.Kind != kind {
			t.Fatalf("want fault %v, got %v", kind, err)
		}
	}
	missing, filled := ports.GeoFillQuery{Mode: "missing"}, ports.GeoFillQuery{Mode: "filled"}
	from := time.Date(2000, 12, 31, 22, 0, 0, 0, time.UTC)
	refs := ports.GeoFillQuery{Mode: "references", From: from, Until: from.Add(2 * time.Hour)}
	if p := list(missing, 2).Items[0]; p.ID != id(2) || p.TakenAt != "2000-12-31T23:00:00.123456Z" || p.LocalDateTime != "2001-01-01T07:00:00" || p.ISO == nil || *p.ISO != 200 {
		t.Fatal(p)
	}
	if p := list(refs, 3).Items; p[2].ID != id(15) || p[2].Latitude == nil || *p[2].Latitude != 0 ||
		p[0].ID != id(18) || p[0].Longitude == nil || *p[0].Longitude != 0 {
		t.Fatal(p)
	}
	options, err := s.GeoFillOptions(ctx, owner)
	if err != nil || !slices.Equal(options.Cameras, []string{"Camera A"}) || !slices.Equal(options.Years, []int{2001}) {
		t.Fatal(options, err)
	}
	list(ports.GeoFillQuery{Mode: "missing", Year: 2000}, 0)
	filter := ports.GeoFillQuery{Mode: "missing", AlbumID: id(8000), Camera: "Camera A", Year: 2001}
	list(filter, 0)
	exec(`INSERT INTO album_user VALUES ($1,$2)`, id(8000), owner)
	list(filter, 1)
	_, err = s.GeoFillList(ctx, owner, ports.GeoFillQuery{Mode: "missing", Cursor: "invalid"})
	isFault(err, domain.Invalid)
	city, state, country := "New", "State", "Country"
	confirm := func(ids ...string) error {
		return s.ConfirmGeoFill(ctx, owner, "batch", ids, 0, -123.123456789, domain.GeodataLocation{City: &city, State: &state, Country: &country})
	}
	for i := 3; i <= 14; i++ {
		isFault(confirm(id(1), id(i)), domain.Conflict)
	}
	isFault(confirm(id(17)), domain.Conflict)
	isFault(confirm(id(19)), domain.Conflict)
	isFault(s.ConfirmGeoFill(ctx, owner, "batch", []string{id(1)}, 0, 0, domain.GeodataLocation{}), domain.Invalid)
	list(missing, 2)
	list(filled, 0)
	ids := []string{id(1), id(2)}
	if err = confirm(ids...); err != nil {
		t.Fatal(err)
	}
	isFault(confirm(ids...), domain.Conflict)
	list(missing, 0)
	list(refs, 3)
	if p := list(filled, 2).Items[0]; p.Batch != "batch" || p.Embedded == nil || *p.Embedded || p.Latitude == nil || *p.Latitude != 0 {
		t.Fatal(p)
	}
	check := func(q string, args ...any) {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, q, args...).Scan(&ok); err != nil || !ok {
			t.Fatal(q, err)
		}
	}
	// 调用真实 worker SQL，故意提供冲突的拍摄时间、地点与改动后的 ISO。
	worker := NewIdentityStore(pool)
	checkDate := func(photo string, locked bool) {
		t.Helper()
		saved, err := worker.WorkerMetadataSavedDate(ctx, photo)
		if err != nil || !locked && saved != nil || locked && (saved == nil || !saved.GeoFill ||
			saved.DateTimeOriginal == nil || saved.DateTimeOriginal.UTC().Format(time.RFC3339Nano) != "2000-12-31T23:00:00.123456Z" ||
			saved.TimeZone == nil || *saved.TimeZone != "UTC+8") {
			t.Fatalf("expected geo lock %v, got %+v: %v", locked, saved, err)
		}
	}
	checkDate(id(1), true)
	update := ports.WorkerMetadataAssetUpdate{ID: id(1), KeepCapture: true, ModifiedAt: from, Dates: ports.WorkerMetadataDates{DateTimeOriginal: from, LocalDateTime: from}}
	if err = worker.SaveWorkerMetadataAsset(ctx, update); err != nil {
		t.Fatal(err)
	}
	extracted := []byte(fmt.Sprintf(`{"assetId":%q,"dateTimeOriginal":"2005-01-01T00:00:00Z","timeZone":"UTC",
	"latitude":5,"longitude":6,"city":"Other","state":"Other","country":"Other","iso":400,"description":""}`, id(1)))
	if err = worker.SaveWorkerMetadataExif(ctx, extracted, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	checkDate(id(1), true)
	// 补位锁和拍摄白平衡同存。旧文件的迟到结果不能覆盖当前照片，缺失时只清除此键。
	t.Run("WhiteBalance", func(t *testing.T) {
		exec(`UPDATE asset SET checksum=decode('ab','hex') WHERE id=$1`, id(1))
		save := func(src, value string) {
			t.Helper()
			data := fmt.Appendf(nil, `%s,"wbSource":%q,"whiteBalance":%s}`, extracted[:len(extracted)-1], src, value)
			if err := worker.SaveWorkerMetadataExif(ctx, data, nil, nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		read := func() *domain.AssetEXIF {
			t.Helper()
			var data []byte
			if err := pool.QueryRow(ctx, `SELECT (SELECT value FROM asset_metadata WHERE "assetId"=$1 AND key='fork.white-balance')`, id(1)).Scan(&data); err != nil {
				t.Fatal(err)
			}
			var v domain.AssetEXIF
			if len(data) > 0 {
				if err := json.Unmarshal(data, &v.WhiteBalance); err != nil {
					t.Fatal(err)
				}
			}
			return &v
		}
		save("ab", `{"mode":"Auto1","temperature":5360,"fineTune":"0 / 0"}`)
		save("cd", "null")
		wb := read().WhiteBalance
		if wb == nil || wb.Mode != "Auto1" || wb.Temperature != 5360 || wb.FineTune != "0 / 0" {
			t.Fatal(wb)
		}
		save("ab", "null")
		if read().WhiteBalance != nil {
			t.Fatal("old white balance retained")
		}
	})
	check(`SELECT latitude=0 AND longitude=-123.123456789 AND city='New' AND state='State' AND country='Country'
 AND iso=400 AND "lockedProperties"='{fork.geo-fill}' AND "timeZone"='UTC+8'
 AND "dateTimeOriginal"='2000-12-31T23:00:00.123456Z' FROM asset_exif WHERE "assetId"=$1`, id(1))
	check(`SELECT "updatedAt">'2000-01-01' AND "localDateTime"='2001-01-01T07:00:00.123456Z'
 AND "fileCreatedAt"='2000-12-31T23:00:00.123456Z' AND "fileModifiedAt"=$2 FROM asset WHERE id=$1`, id(1), from)
	isFault(s.UndoGeoFill(ctx, owner, "wrong", ids), domain.Conflict)
	isFault(s.UndoGeoFill(ctx, other, "batch", ids), domain.Conflict)
	exec(`UPDATE asset_exif SET longitude=3 WHERE "assetId"=$1`, id(2))
	isFault(s.UndoGeoFill(ctx, owner, "batch", ids), domain.Conflict)
	list(filled, 1)
	exec(`UPDATE asset_exif SET longitude=-123.123456789,state='Changed' WHERE "assetId"=$1`, id(2))
	if err = s.UndoGeoFill(ctx, owner, "batch", ids); err != nil {
		t.Fatal(err)
	}
	checkDate(id(1), false)
	check(`SELECT latitude IS NULL AND city IS NULL AND state IS NULL AND country IS NULL AND "lockedProperties" IS NULL FROM asset_exif WHERE "assetId"=$1`, id(1))
	check(`SELECT city='Existing' AND state='Changed' AND "lockedProperties"='{description}' FROM asset_exif WHERE "assetId"=$1`, id(2))
	if err = confirm(ids...); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE asset_metadata SET value=value||'{"embedded":true}' WHERE "assetId"=$1`, id(1))
	isFault(s.UndoGeoFill(ctx, owner, "batch", ids), domain.Conflict)
	list(filled, 2)
	lat, lon := 1.0, 2.0
	for i, single := range []bool{true, false} {
		if err = s.PatchEXIF(ctx, owner, ids[i:i+1], domain.EXIFPatch{Latitude: &lat, Longitude: &lon}, single); err != nil {
			t.Fatal(err)
		}
		checkDate(ids[i], false)
		check(`SELECT latitude=1 AND longitude=2 AND NOT ('fork.geo-fill'=ANY("lockedProperties")) AND 'latitude'=ANY("lockedProperties") FROM asset_exif WHERE "assetId"=$1`, ids[i])
	}
	check(`SELECT city IS NULL AND state IS NULL FROM asset_exif WHERE "assetId"=$1`, id(1))
	list(refs, 3)
	list(filled, 0)
	seed(100, 300)
	first := list(missing, 200)
	if first.NextCursor == "" {
		t.Fatal("missing next cursor")
	}
	if err = confirm(id(101)); err != nil {
		t.Fatal(err)
	}
	missing.Cursor = first.NextCursor
	if p := list(missing, 1); p.Items[0].ID != id(100) || p.NextCursor != "" {
		t.Fatal(p)
	}
	// 两页以相反顺序同时提交，必须只有一批成功，另一批不能覆盖其中任何一张。
	start := make(chan struct{})
	done := make(chan error, 2)
	for i, group := range [][]string{{id(102), id(103)}, {id(103), id(102)}} {
		go func() {
			<-start
			done <- s.ConfirmGeoFill(ctx, owner, id(7000+i), group, float64(i), 1, domain.GeodataLocation{})
		}()
	}
	close(start)
	a, b := <-done, <-done
	if a == nil {
		a, b = b, a
	}
	isFault(a, domain.Conflict)
	if b != nil {
		t.Fatal(b)
	}
	check(`SELECT count(*)=2 AND count(DISTINCT value->>'batch')=1 FROM asset_metadata
 WHERE "assetId"=ANY($1::uuid[]) AND key='fork.geo-fill'`, []string{id(102), id(103)})

	t.Run("heat", func(t *testing.T) {
		heat := func(b *ports.GeoHeatBounds) []ports.GeoHeatPoint {
			t.Helper()
			points, err := s.GeoFillHeat(ctx, owner, b)
			if err != nil || points == nil {
				t.Fatal(points, err)
			}
			return points
		}
		view := &ports.GeoHeatBounds{West: 121, South: 31, East: 122, North: 32}
		if got := heat(view); len(got) != 0 {
			t.Fatal(got)
		}
		seed(20, 35)
		// 同一地点跨年份拍摄，包含没有 EXIF 日期的照片，参考坐标须来自真实照片。
		exec(`UPDATE asset_exif SET latitude=31.25,longitude=121.2501 WHERE "assetId" BETWEEN $1 AND $2 OR "assetId" BETWEEN $3 AND $4`, id(4), id(10), id(19), id(24))
		exec(`UPDATE asset_exif SET longitude=121.2502,"dateTimeOriginal"=NULL WHERE "assetId"=$1`, id(21))
		exec(`UPDATE asset_exif SET longitude=121.25035,"dateTimeOriginal"='2025-12-01T00:00Z' WHERE "assetId"=$1`, id(22))
		exec(`UPDATE asset_exif SET "lockedProperties"='{fork.geo-fill}' WHERE "assetId"=$1`, id(23))
		exec(`INSERT INTO asset_metadata VALUES ($1,'fork.geo-fill','{}')`, id(24))
		want := ports.GeoHeatPoint{ID: id(21), Latitude: 31.25, Longitude: 121.2502, Count: 3}
		if got := heat(view); len(got) != 1 || got[0] != want {
			t.Fatal(got)
		}
		// 最大边界归入末格，热点数量仍受限。缩小视野后重新细分。
		exec(`UPDATE asset_exif SET latitude=32,longitude=122 WHERE "assetId"=$1`, id(25))
		if got := heat(view); len(got) != 2 || got[0] != want || got[1].ID != id(25) {
			t.Fatal(got)
		}
		if got := heat(&ports.GeoHeatBounds{West: 121.25, South: 31.25, East: 121.251, North: 31.251}); len(got) != 3 {
			t.Fatal(got)
		}
		exec(`UPDATE asset_exif SET latitude=15,longitude=179 WHERE "assetId"=$1`, id(26))
		exec(`UPDATE asset_exif SET latitude=15,longitude=-179 WHERE "assetId"=$1`, id(27))
		exec(`UPDATE asset_exif SET latitude=15,longitude=substr("assetId"::text,35,2)::int WHERE "assetId" BETWEEN $1 AND $2`, id(28), id(35))
		if got := heat(&ports.GeoHeatBounds{West: 179, South: 14, East: -179, North: 16}); len(got) != 2 || got[0].ID != id(26) || got[1].ID != id(27) {
			t.Fatal(got)
		}
		if got := heat(nil); len(got) != 8 || got[1] != want {
			t.Fatal(got)
		}
		// 覆盖全部 6400 格，另加东北角边界照片，验证没有丢掉或重复计算任何照片。
		seed(10000, 16400)
		exec(`UPDATE asset_exif SET latitude=-80+(n/80)+0.5, longitude=10+(n%80)+0.5
 FROM (SELECT id, right(id::text,12)::int-10000 AS n FROM asset WHERE id BETWEEN $1 AND $2) a
 WHERE "assetId"=a.id`, id(10000), id(16399))
		exec(`UPDATE asset_exif SET latitude=0,longitude=90 WHERE "assetId"=$1`, id(16400))
		full := heat(&ports.GeoHeatBounds{West: 10, South: -80, East: 90, North: 0})
		var total int64
		for _, point := range full {
			total += point.Count
		}
		if len(full) != 6400 || full[0].Count != 2 || total != 6401 {
			t.Fatal(len(full), total)
		}
	})
}
