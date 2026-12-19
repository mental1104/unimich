package postgres

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"testing"
)

func TestCurrentCaptions(t *testing.T) {
	dsn := os.Getenv("UNIMICH_CAPTION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated caption database required")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `CREATE TEMP TABLE fork_video_transcript_current ("assetId" text,"transcriptId" int);
 CREATE TEMP TABLE fork_video_transcript_cue ("transcriptId" int,ordinal int,"startMs" int,"endMs" int,text text);
 INSERT INTO fork_video_transcript_current VALUES('movie',2),('other',3);
 INSERT INTO fork_video_transcript_cue VALUES(1,1,0,100,'old'),(3,1,0,100,'other'),(2,2,200,300,'two'),(2,1,10,150,'one')`)
	if err != nil {
		t.Fatal(err)
	}
	store := &MediaStore{pool: pool, speechIndexed: true}
	cues, err := store.AssetCaptions(ctx, "movie")
	if err != nil || len(cues) != 2 || cues[0].Text != "one" || cues[1].StartMS != 200 {
		t.Fatal(cues, err)
	}
	if cues, err = store.AssetCaptions(ctx, "none"); err != nil || len(cues) != 0 {
		t.Fatal(cues, err)
	}
}
