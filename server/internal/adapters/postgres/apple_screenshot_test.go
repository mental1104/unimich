package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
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
 CREATE TEMP TABLE asset(id int, type text,width int,height int,"originalFileName" text);
 CREATE TEMP TABLE asset_exif("assetId" int,description text,make text,model text,"lensModel" text,"fNumber" float,iso int,"exposureTime" text,"focalLength" float);
 INSERT INTO asset VALUES
 (1,'IMAGE',1179,2556,'IMG_1101.PNG'),(2,'IMAGE',2388,1668,'x.jpg'),
 (3,'IMAGE',2556,1179,'x.heic'),(4,'IMAGE',1668,2224,'IMG_0022 (1).png'),
 (5,'IMAGE',1920,1080,'IMG_0102.PNG'),(6,'VIDEO',1179,2556,'x.mov'),
 (7,'IMAGE',1179,2556,'IMG_0001.PNG'),(8,'IMAGE',1668,2388,'photo.jpg'),
 (9,'IMAGE',1280,720,'IMG_1001.PNG'),(10,'IMAGE',1179,2087,'x.png'),(11,'IMAGE',719,1560,'old.jpeg'),(12,'IMAGE',1560,719,'other.png'),(13,'IMAGE',719,1560,'camera.jpeg'),
 (14,'IMAGE',1024,768,'IMG_1234.JPG'),(15,'IMAGE',1536,2048,'IMG_1235.jpg'),
 (16,'IMAGE',2048,1536,'IMG_1236.jpg'),(17,'IMAGE',4032,3024,'IMG_1237.jpg'),
 (18,'IMAGE',2360,1640,'IMG_1238.PNG');
 INSERT INTO asset_exif SELECT id, case when id in (2,3,6,10) then 'Screenshot' end, null,case when id=13 then 'camera' end,null,case when id=7 then 2 end,case when id=16 then 100 end,null,null FROM asset;`)
	if err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]string{"forkIphoneScreenshot": "1,3,11", "forkIpadScreenshot": "2,4,14,15,18", "isScreenshot": "1,7"} {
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
