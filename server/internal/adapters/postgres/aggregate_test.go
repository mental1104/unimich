package postgres

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/domain"
)

func TestSearchAggregate(t *testing.T) {
	if os.Getenv("UNIMICH_AGGREGATE_TEST") != "isolated" {
		t.Skip("requires isolated aggregate_test")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=aggregate_test")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := &MediaStore{pool: pool}
	_, err = pool.Exec(ctx, `
 CREATE TABLE "user"(id uuid,"deletedAt" timestamptz);
 CREATE TABLE partner("sharedById" uuid,"sharedWithId" uuid,"inTimeline" boolean);
 CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,type text,visibility text,"deletedAt" timestamptz,"fileCreatedAt" timestamptz,"originalFileName" text,"isFavorite" boolean,width int,height int);
 CREATE TABLE asset_exif("assetId" uuid,make text,model text,"lensModel" text,"fileSizeInByte" bigint,"focalLength" float8,"fNumber" float8,iso int,"exposureTime" text,city text,country text,rating int,"autoStackId" text);
 INSERT INTO "user" VALUES(md5('1')::uuid,null),(md5('2')::uuid,null);
 INSERT INTO partner VALUES(md5('2')::uuid,md5('1')::uuid,true);
 INSERT INTO asset SELECT md5(n::text)::uuid,md5(o::text)::uuid,'IMAGE',v,case when n=8 then now() end,'2021-12-31T16:05Z',f,true,100,100 FROM (VALUES
 (1,1,'timeline','A.NEF'),(2,1,'timeline','A.JPG'),(3,2,'timeline','B.jpg'),(4,1,'archive','C.jpg'),(5,2,'archive','D.jpg'),(6,1,'hidden','E.jpg'),(7,1,'locked','F.jpg'),(8,1,'timeline','G.jpg'),(9,3,'timeline','H.jpg'),(10,1,'timeline','Screenshot.png')) AS x(n,o,v,f);
 INSERT INTO asset_exif("assetId",model,"fileSizeInByte","focalLength","autoStackId") SELECT id,'test',10,24,'burst' FROM asset WHERE "ownerId"=md5('1')::uuid;`)
	if err != nil {
		t.Fatal(err)
	}
	q := domain.AggregateQuery{GroupBy: []string{"year", "model", "type"}, Metrics: []string{"count", "totalSize", "distinctDays", "favoriteCount"}, Timezone: "Asia/Shanghai", Scope: "visible", Limit: 10}
	check := func(want string) {
		t.Helper()
		out, err := s.SearchAggregate(ctx, "c4ca4238-a0b9-2382-0dcc-509a6f75849b", q)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(out.Rows)
		if string(b) != want {
			t.Fatal(string(b), want)
		}
	}
	check(`[[2022,"test","IMAGE",3,30,1,3],[2022,null,"IMAGE",1,null,1,0]]`)
	q.IncludeArchived = true
	q.Scope = "shared"
	check(`[[2022,null,"IMAGE",1,null,1,0]]`)
	q.Scope = "owner"
	q.ExcludeScreenshots = true
	q.Timezone = "UTC"
	check(`[[2021,"test","IMAGE",3,30,1,3]]`)
	q.IncludeArchived = false
	q.GroupBy = []string{"focalLength"}
	q.BucketBy = "focalLength"
	q.Boundaries = []float64{24, 35}
	q.Metrics = []string{"rawJpegPairs", "burstGroups", "count", "captureCount"}
	check(`[["[24,35)",1,1,2,1]]`)
	q.Deduplication = "rawJpeg"
	check(`[["[24,35)",1,1,1,1]]`)
	q.Deduplication = "burst"
	q.Metrics = []string{"count"}
	check(`[["[24,35)",1]]`)
}
