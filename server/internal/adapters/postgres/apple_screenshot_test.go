package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

func TestAppleScreenshotMembership(t *testing.T) {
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
 -- 不提供目录、文件名或 EXIF，确保这些字段不会参与分类。
 CREATE TEMP TABLE asset(id int, type text,width int,height int);
 INSERT INTO asset VALUES
 (1,'IMAGE',1179,2556),(2,'IMAGE',2388,1668),(3,'IMAGE',2556,1179),
 (4,'IMAGE',1668,2224),(5,'IMAGE',1920,1080),(6,'VIDEO',1179,2556),
 (7,'IMAGE',719,1560),(8,'IMAGE',1560,719),(9,'IMAGE',1280,720),
 (10,'IMAGE',1179,2087),(11,'IMAGE',1024,768),(12,'IMAGE',1536,2048),
 (13,'IMAGE',2048,1536),(14,'IMAGE',4032,3024),(15,'IMAGE',2360,1640),
 (16,'VIDEO',1668,2388),(17,'IMAGE',null,2388),(18,'IMAGE',1179,null);`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sizes []string
		want  string
	}{
		{[]string{"1179x2556"}, "1,6"},
		{[]string{"1179x2556:rotate", "2388x1668"}, "1,2,3,6"},
		{[]string{"1179x2087", "2556x1179"}, "3,10"},
		{[]string{"tall-portrait"}, "1,6,7"},
	} {
		b := searchSQL{}
		pred, err := b.structuredCondition(domain.SearchCondition{Field: "forkPixelSize", Operator: "in", Value: domain.SearchValue{Kind: domain.SearchTexts, Texts: tc.sizes}})
		if err != nil {
			t.Fatal(err)
		}
		var got string
		err = conn.QueryRow(ctx, `SELECT string_agg(id::text,',' order by id) FROM asset WHERE `+pred, b.args...).Scan(&got)
		if err != nil || got != tc.want {
			t.Fatalf("%v: got %q want %q err %v", tc.sizes, got, tc.want, err)
		}
	}
	for field, want := range map[string]string{"forkIphoneScreenshot": "1,3,7", "forkIpadScreenshot": "2,4,11,12,13,15", "isScreenshot": "1"} {
		pred, ok := mediaSearchPredicate(field, "")
		if !ok {
			t.Fatal(field)
		}
		var got string
		err = conn.QueryRow(ctx, `SELECT string_agg(id::text,',' order by id) FROM asset WHERE `+pred).Scan(&got)
		if err != nil || got != want {
			t.Fatalf("%s: got %q want %q err %v", field, got, want, err)
		}
	}
}
