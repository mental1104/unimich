package postgres

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"testing"
	"time"
)

func TestResearchSQLVisibilityVersionsAndDates(t *testing.T) {
	dsn := os.Getenv("UNIMICH_RESEARCH_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated research_test database")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil || cfg.ConnConfig.Database != "research_test" {
		t.Fatal("isolated database required")
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(sql string) {
		t.Helper()
		if _, e := pool.Exec(t.Context(), sql); e != nil {
			t.Fatal(e)
		}
	}
	exec(`CREATE TEMP TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,checksum bytea DEFAULT decode('ff','hex'),"isEdited" bool DEFAULT false,type text DEFAULT 'IMAGE',visibility text DEFAULT 'timeline',status text DEFAULT 'active',"deletedAt" timestamptz,"isOffline" bool DEFAULT false,"localDateTime" timestamp DEFAULT '2026-12-15',"isFavorite" bool DEFAULT false);
 CREATE TEMP TABLE asset_exif("assetId" uuid PRIMARY KEY,make text,model text,"lensModel" text,"focalLength" float8,"fNumber" float8,"exposureTime" text,iso int,rating int);
 CREATE TEMP TABLE asset_file("assetId" uuid,type text,"isEdited" bool,"updateId" uuid);
 CREATE TEMP TABLE fork_asset_capture(asset_id uuid PRIMARY KEY,source_revision text,compensation_ev float8,wb_mode text,temperature_k int,focus_mode text,metering_mode text);
 CREATE TEMP TABLE fork_asset_histogram(asset_id uuid PRIMARY KEY,source_revision text,pixel_count bigint,luma_bins int[],luma0_ratio float8,luma255_ratio float8,pixel_source text,color_space text,algorithm_version int);
 CREATE FUNCTION public.fork_capture_revision(a asset) RETURNS text LANGUAGE sql AS $$ SELECT a.id::text $$;
 INSERT INTO asset(id,"ownerId") SELECT ('00000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid,'00000000-0000-4000-8000-000000000099' FROM generate_series(1,21) n;
 INSERT INTO asset_exif SELECT id,'maker','camera','lens',35,4,'1/125',100,4 FROM asset;
 INSERT INTO fork_asset_capture(asset_id,source_revision,compensation_ev) SELECT id,id::text,0 FROM asset;
 INSERT INTO fork_asset_histogram VALUES('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000001',10,ARRAY[5,5],0.5,0,'preview','srgb',1);
 UPDATE asset SET "ownerId"='00000000-0000-4000-8000-000000000098' WHERE id::text LIKE '%000002';
 UPDATE asset SET visibility='archive' WHERE id::text LIKE '%000003';
 UPDATE asset SET visibility='locked' WHERE id::text LIKE '%000004';
 UPDATE asset SET "deletedAt"=now() WHERE id::text LIKE '%000005';
 UPDATE asset SET status='trashed' WHERE id::text LIKE '%000006';
 UPDATE asset SET "isOffline"=true WHERE id::text LIKE '%000007';
 UPDATE asset SET type='VIDEO' WHERE id::text LIKE '%000008';
 UPDATE asset SET "localDateTime"='2025-01-01' WHERE id::text LIKE '%000009';
 UPDATE fork_asset_capture SET source_revision='stale' WHERE asset_id::text LIKE '%000010';
 UPDATE asset SET "isEdited"=true WHERE id::text LIKE '%000011';
 DELETE FROM asset_exif WHERE "assetId"::text LIKE '%000012';
 UPDATE asset_exif SET "fNumber"=NULL WHERE "assetId"::text LIKE '%000013';
 UPDATE asset_exif SET "fNumber"=0 WHERE "assetId"::text LIKE '%000014';
 UPDATE asset_exif SET "fNumber"='Infinity' WHERE "assetId"::text LIKE '%000015';
 UPDATE asset_exif SET "fNumber"='NaN' WHERE "assetId"::text LIKE '%000016';
 UPDATE asset_exif SET "exposureTime"='1/0' WHERE "assetId"::text LIKE '%000017';
 UPDATE asset_exif SET "exposureTime"='0' WHERE "assetId"::text LIKE '%000018';
 UPDATE asset_exif SET "exposureTime"=' ' WHERE "assetId"::text LIKE '%000019';
 UPDATE asset_exif SET "exposureTime"='not-a-time' WHERE "assetId"::text LIKE '%000020';
 UPDATE asset_exif SET "focalLength"=NULL WHERE "assetId"::text LIKE '%000021';`)
	defer pool.Exec(context.Background(), `DROP FUNCTION public.fork_capture_revision(asset)`)
	store := &MediaStore{pool: pool}
	rows := []ports.ResearchPhoto{}
	visit := func(batch []ports.ResearchPhoto) error { rows = append(rows, batch...); return nil }
	owner := "00000000-0000-4000-8000-000000000099"
	if e := store.ScanResearch(t.Context(), owner, ports.ResearchScope{}, []string{"focal", "ev", "brightness", "black"}, "", "", visit); e != nil {
		t.Fatal(e)
	}
	if len(rows) != 5 {
		t.Fatalf("visible=%d", len(rows))
	}
	store.Portraits = func(user string) (map[string]ports.PortraitFeature, error) {
		if user != owner {
			t.Fatal("wrong owner")
		}
		return map[string]ports.PortraitFeature{
			rows[0].ID: {FramingKey: ports.FramingKey{Version: rows[0].Version}, Guide: &ports.PortraitGuide{Target: ports.FramingPoint{X: .1, Y: .85}}, Placement: "center", Shot: "full"},
			rows[1].ID: {FramingKey: ports.FramingKey{Version: "stale"}, Placement: "center", Shot: "full"},
			rows[2].ID: {FramingKey: ports.FramingKey{Version: rows[2].Version}, Placement: "center", Shot: "waist"},
		}, nil
	}
	cond, err := store.portraitConditions(t.Context(), owner, domain.StructuredSearch{Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{
		{Field: "forkPlacement", Operator: "in", Value: domain.SearchValue{Texts: []string{"center"}}},
		{Field: "forkShot", Operator: "in", Value: domain.SearchValue{Texts: []string{"full"}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	matched := cond.args[len(cond.args)-1].([]string)
	if len(matched) != 1 || matched[0] != rows[0].ID {
		t.Fatal(matched)
	}
	for zone, want := range map[string]int{"grid6": 1, "heat81": 1, "farLeft": 1, "farRight": 0, "grid0": 0} {
		b, e := store.portraitConditions(t.Context(), owner, domain.StructuredSearch{Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{{Field: "forkPlacement", Operator: "in", Value: domain.SearchValue{Texts: []string{zone}}}}}})
		if e != nil || len(b.args[len(b.args)-1].([]string)) != want {
			t.Fatal(zone, e)
		}
	}
	if rows[0].Values["brightness"] != 0.5 || rows[0].Values["black"] != 50.0 || rows[0].Values["ev"] != 0.0 {
		t.Fatal(rows[0])
	}
	for _, p := range rows {
		if p.ID >= "00000000-0000-4000-8000-000000000012" && p.ID <= "00000000-0000-4000-8000-000000000020" {
			t.Fatal("invalid capture EXIF entered research", p.ID)
		}
		if p.ID == "00000000-0000-4000-8000-000000000010" && p.Values["ev"] != nil {
			t.Fatal("stale capture leaked")
		}
		if p.ID == "00000000-0000-4000-8000-000000000021" && p.Values["focal"] != nil {
			t.Fatal("missing exif fabricated")
		}
	}
	rows = nil
	if e := store.ScanResearch(t.Context(), owner, ports.ResearchScope{}, []string{"focal"}, "2026-12-15", "2026-12-15", visit); e != nil || len(rows) != 4 {
		t.Fatal("date range", len(rows), e)
	}
	rows = nil
	if e := store.ScanResearch(t.Context(), "00000000-0000-4000-8000-000000000098", ports.ResearchScope{}, []string{"focal"}, "", "", visit); e != nil || len(rows) != 1 || rows[0].ID != "00000000-0000-4000-8000-000000000002" {
		t.Fatal("owner isolation", rows, e)
	}

	exec(`CREATE TEMP TABLE user_metadata("userId" uuid,key text,value jsonb,PRIMARY KEY("userId",key))`)
	ctx := t.Context()
	g, e := store.Gear(ctx, owner)
	if e != nil || len(g.Cameras) != 0 {
		t.Fatal(e, g)
	}
	g = ports.Gear{Revision: "1", Cameras: []ports.Camera{{Model: "maker camera"}}}
	if ok, e := store.ReplaceGear(ctx, owner, "", g); !ok || e != nil {
		t.Fatal(e)
	}
	if ok, e := store.ReplaceGear(ctx, owner, "", g); ok || e != nil {
		t.Fatal(e)
	}
	loaded, e := store.Gear(ctx, owner)
	if e != nil || loaded.Revision != "1" {
		t.Fatal(e, loaded)
	}
	if ok, e := store.ReplaceGear(ctx, owner, "1", ports.Gear{Revision: "2", Cameras: []ports.Camera{}}); !ok || e != nil {
		t.Fatal(e)
	}
	other, e := store.Gear(ctx, "00000000-0000-4000-8000-000000000098")
	if e != nil || len(other.Cameras) > 0 {
		t.Fatal(e)
	}
	models := []string{"maker camera"}
	a, e := store.ResearchStamps(ctx, owner, models)
	if e != nil || a[models[0]] == "" {
		t.Fatal(a, e)
	}
	exec(`UPDATE asset SET "isFavorite"=true WHERE id::text LIKE '%000001'`)
	b, e := store.ResearchStamps(ctx, owner, models)
	if e != nil || a[models[0]] == b[models[0]] {
		t.Fatal(b, e)
	}

	run, cancel := context.WithCancel(ctx)
	defer cancel()
	svc := application.NewFraming(store, storage.NewFramingIndex(t.TempDir()))
	svc.StartReports(run)
	actor := domain.Actor{User: domain.User{ID: owner}}
	g.Revision = "2"
	saved, e := svc.Register(run, actor, g)
	if e != nil {
		t.Fatal(e)
	}
	check := func(fav int) {
		t.Helper()
		for range 300 {
			r, err := svc.Report(run, actor)
			if err != nil {
				t.Fatal(err)
			}
			if r != nil {
				y := r.Reports["maker camera"].Years["2026"]
				if c := y.Rows["camera"]["maker camera"]; c.Total != 4 || c.Rated != 4 || c.High != 4 || c.Favorites != fav || len(y.Days) != 1 || y.Rows["hour"]["00"].Total != 4 || y.Rows["ev"]["__missing"].Total != 1 || y.Rows["aperture"]["__missing"].Total != 0 {
					t.Fatal(c)
				}
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("report timeout")
	}
	check(1)
	exec(`UPDATE asset SET "isFavorite"=false`)
	check(0)
	saved.Cameras = []ports.Camera{}
	if _, e := svc.Register(ctx, actor, saved); e != nil {
		t.Fatal(e)
	}
	if r, e := svc.Report(ctx, actor); e != nil || len(r.Reports) != 0 {
		t.Fatal(e)
	}
}
