package main

import (
	"context"
	"github.com/jackc/pgx/v5"
	"os"
	"testing"
)

// 仅在空白的一次性测试库运行。
func TestTranscriptDatabase(t *testing.T) {
	if os.Getenv("UNIMICH_SPEECH_TEST_DB") != "speech_test" || os.Getenv("PGDATABASE") != "speech_test" {
		t.Skip("requires speech_test")
	}
	ctx := t.Context()
	db, err := pgx.Connect(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	exec := func(q string) {
		t.Helper()
		if _, e := db.Exec(ctx, q); e != nil {
			t.Fatal(e)
		}
	}
	exec(`create extension pg_trgm;
 create function f_unaccent(text) returns text immutable language sql as 'select $1';
 create function fork_search_short_grams_v1(text) returns text[] immutable language sql as 'select array[substr($1,1,2)]';
 create table asset(id uuid primary key,type text,visibility text,"deletedAt" timestamptz,"isOffline" bool,duration int,"originalPath" text,"createdAt" timestamptz,"backupSourceId" uuid,"contentChecksum" bytea,checksum bytea,"originalFileName" text);
 create table fork_asset_version("assetId" uuid,current bool,"fileSHA1" bytea,"contentId" uuid);
 create table fork_content_object(id uuid,path text);
 create table fork_iphone_source_snapshot("sourceId" uuid,path text,checksum bytea);
 insert into asset values(gen_random_uuid(),'VIDEO','timeline',null,false,10000,'/synthetic',now(),null,null,'abc');`)
	sql, e := os.ReadFile("../../db/maintenance/video-speech.sql")
	if e != nil {
		t.Fatal(e)
	}
	exec(string(sql))
	t.Setenv("SPEECH_SINCE", "2000-01-01T00:00:00Z")
	all, e := inventory(ctx, false)
	if e != nil || len(all) != 1 {
		t.Fatal(e, len(all))
	}
	a := all[0]
	r := result{State: "subtitles", Language: "zh", Device: "cuda", Cues: []cue{{StartMS: 10, EndMS: 500, Text: "温州"}, {StartMS: 800, EndMS: 1010, Text: "海边拍日落"}}}
	for range 2 {
		if e = save(ctx, a, r); e != nil {
			t.Fatal(e)
		}
	}
	bad := r
	bad.Cues = []cue{{StartMS: 900, EndMS: 100, Text: "invalid"}}
	if save(ctx, a, bad) == nil {
		t.Fatal("invalid cue accepted")
	}
	check := func(tbl string, n int) {
		t.Helper()
		var got int
		if err := db.QueryRow(ctx, "select count(*) from "+tbl).Scan(&got); err != nil || got != n {
			t.Fatal(tbl, got, err)
		}
	}
	check("fork_video_transcript", 1)
	check("fork_video_transcript_cue", 2)
	check("fork_video_transcript_current where text like '%海边拍日落%'", 1)
	exec("update asset set checksum='def'")
	if e := save(ctx, a, r); e != nil {
		t.Fatal(e)
	}
	check("fork_video_transcript_current", 0)
	t.Setenv("SPEECH_SINCE", "2100-01-01T00:00:00Z")
	all, e = inventory(ctx, true)
	if e != nil || len(all) != 1 {
		t.Fatal(e, len(all))
	}
	if err := save(context.Background(), all[0], result{Device: "nas", State: "noSpeech"}); err != nil {
		t.Fatal(err)
	}
	check("fork_video_transcript", 2)
	check("fork_video_transcript_search", 0)
	exec("delete from asset")
	check("fork_video_transcript", 0)
	check("fork_video_transcript_cue", 0)
	exec(`insert into asset select gen_random_uuid(),'VIDEO','timeline',null,false,10000,'/early',now(),null,null,'abc','clip.InSv' from generate_series(1,33);
 insert into asset values(gen_random_uuid(),'VIDEO','timeline',null,false,10000,'/later',now()+interval '1 day',null,null,'xyz','clip.mp4');`)
	all, e = inventory(ctx, true)
	if e != nil || len(all) != 32 || all[0].path != "/later" || all[1].path != "/early" {
		t.Fatal("bulk must defer INSV across pages", e)
	}
	all, e = inventory(ctx, false)
	if e != nil || len(all) != 34 || all[0].path != "/early" {
		t.Fatal("incremental order changed", e)
	}
}
