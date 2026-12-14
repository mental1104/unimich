package postgres

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/capture"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/histogram"
	"github.com/mental1104/immich/server/internal/whitebalance"
)

// 只在本机隔离的空库上执行，使用正式建表文件和 sqlc 查询，事务结束后全部回滚。
func TestCaptureStore(t *testing.T) {
	if os.Getenv("UNIMICH_CAPTURE_STORE_TEST") != "isolated" {
		t.Skip("requires isolated capture_store_test PostgreSQL")
	}
	ctx := t.Context()
	db, err := pgx.Connect(ctx, "host=/var/run/postgresql user=postgres dbname=capture_store_test")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	schema := os.Getenv("UNIMICH_CAPTURE_SCHEMA_DIR")
	if schema == "" {
		schema = "../../../db/schema"
	}
	load := func(file string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(schema, file))
		if err != nil {
			t.Fatal(err)
		}
		exec(string(b))
	}
	exec(`CREATE FUNCTION public.immich_uuid_v7() RETURNS uuid LANGUAGE sql AS 'SELECT gen_random_uuid()';
	      CREATE FUNCTION public.uuid_generate_v4() RETURNS uuid LANGUAGE sql AS 'SELECT gen_random_uuid()';`)
	load("user_resources.sql")
	load("media.sql")
	exec(`ALTER TABLE asset ADD PRIMARY KEY (id);
	      ALTER TABLE asset_metadata ADD PRIMARY KEY ("assetId",key);`)
	load("capture.sql")
	const id = "00000000-0000-4000-a000-000000000001"
	exec(`INSERT INTO asset(id,"ownerId",type,"originalPath","fileCreatedAt","fileModifiedAt",checksum,
	    "originalFileName","localDateTime","checksumAlgorithm","isExternal")
	    VALUES ($1,gen_random_uuid(),'IMAGE','/image.jpg',now(),now(),'test','image.jpg',now(),'sha1-path',true)`, id)
	exec(`INSERT INTO asset_metadata("assetId",key,value) VALUES ($1,'fork.white-balance','{"mode":"Manual"}')`, id)
	var revision string
	if err := tx.QueryRow(ctx, `SELECT fork_capture_revision(a) FROM asset a WHERE id=$1`, id).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	read := func() *domain.AssetEXIF {
		t.Helper()
		row, err := sqlcgen.New(tx).PhotoDetailWithBalance(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		asset := assetReadModel(row.Asset)
		asset.EXIF = &domain.AssetEXIF{}
		if err := attachCaptureDetail(&asset, row); err != nil {
			t.Fatal(err)
		}
		return asset.EXIF
	}
	if got := read(); got.WhiteBalance == nil || got.WhiteBalance.Mode != "Manual" || got.Capture != nil || got.Histogram != nil {
		t.Fatal("legacy detail changed")
	}

	result := capture.Result{
		WBMode: new("auto"), WBVariant: new("Auto1"), TemperatureK: new(int16(4100)),
		WBShiftLayout: new("nikon_pair"), WBShift1: new(0.0), WBShift2: new(-0.5),
		WBFineTuneRaw: new("0 / -0.5"), WBSource: new("test"),
		CompensationEV: new(0.0), CompensationSource: new("test"), MeteringMode: new("spot"),
		AutoISO: new(false), StabilizationMode: new("off"), PictureProfile: new("standard"),
		FocusMode: new("af_s"), AFAreaMode: new("single"), FocusAcquired: new(false),
		FocusResultSource: new("test"), AFStable: new(true), AFStableSource: new("test"), AFConfidence: new(int32(0)),
		FocusDistanceM: new(3.25), FocusNearM: new(3.0), FocusFarM: new(4.25),
		Regions: []capture.Region{
			{Kind: "af_box", Ordinal: 1, Source: "test", ReferenceWidth: new(int32(120)), ReferenceHeight: new(int32(80)),
				CenterX: new(int32(0)), CenterY: new(int32(40)), Width: new(int32(12)), Height: new(int32(8))},
			{Kind: "af_point", Ordinal: 1, Source: "test", PointCode: new("A1")},
			{Kind: "af_point", Ordinal: 2, Source: "test", PointCode: new("B2")},
		},
	}
	for range 2 {
		if err := SaveCaptureResult(ctx, tx, id, revision, 1, result); err != nil {
			t.Fatal(err)
		}
	}
	wantWB := whitebalance.Info{Mode: "Auto1", Temperature: 4100, FineTune: "0 / -0.5"}
	if got := read(); !reflect.DeepEqual(got.Capture, &result) || !reflect.DeepEqual(got.WhiteBalance, &wantWB) {
		t.Fatalf("capture roundtrip: %+v", got.Capture)
	}
	// 任一子行错误时，整个替换事务回滚，保留上次有效主行及区域。
	bad := capture.Result{Regions: []capture.Region{{Kind: "af_box", Ordinal: 1, Source: "test"}}}
	if err := pgx.BeginFunc(ctx, tx, func(nested pgx.Tx) error {
		return SaveCaptureResult(ctx, nested, id, revision, 2, bad)
	}); err == nil || !reflect.DeepEqual(read().Capture, &result) {
		t.Fatal("invalid region was not rolled back")
	}
	// 透明图仅三个可见像素。每通道总和为 3，端点比例也用 3 作分母。
	h := histogram.Result{PixelSource: histogram.Original, ColorSpace: "srgb", AlgorithmVersion: 1,
		Width: 2, Height: 2, PixelCount: 3}
	h.LumaBins[0], h.LumaBins[255] = 1, 2
	h.RedBins[1], h.GreenBins[2], h.BlueBins[3] = 3, 3, 3
	if err := SaveCaptureHistogram(ctx, tx, id, revision, h); err != nil {
		t.Fatal(err)
	}
	want := domain.AssetHistogram{Result: h, Luma0Ratio: 1.0 / 3, Luma255Ratio: 2.0 / 3}
	if got := read(); !reflect.DeepEqual(got.Capture, &result) || !reflect.DeepEqual(got.Histogram, &want) {
		t.Fatal("histogram roundtrip or capture changed")
	}
	// 除总和错误一项外，各用例的总和均为 3，分别验证数组形状、下标和单项值。
	for _, invalid := range []string{
		"red_bins[1:255]", "ARRAY[red_bins[1:128],red_bins[129:256]]",
		"array_fill(0,ARRAY[255],ARRAY[0]) || ARRAY[3]", "array_fill(0, ARRAY[256])",
		"array_fill(NULL::int, ARRAY[255]) || ARRAY[3]", "array_fill(0,ARRAY[254]) || ARRAY[4,-1]",
	} {
		err := pgx.BeginFunc(ctx, tx, func(nested pgx.Tx) error {
			_, e := nested.Exec(ctx, "UPDATE fork_asset_histogram SET red_bins="+invalid)
			return e
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("expected check violation for %s, got %v", invalid, err)
		}
	}
	exec(`UPDATE asset SET "originalPath"='/new.jpg'`)
	if got := read(); got.Capture != nil || got.Histogram != nil || got.WhiteBalance != nil {
		t.Fatal("stale capture or histogram shown")
	}
	exec(`UPDATE asset SET "originalPath"='/image.jpg'`)
	if err := SaveCaptureResult(ctx, tx, id, revision, 2, capture.Result{}); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.Capture != nil || got.WhiteBalance != nil || !reflect.DeepEqual(got.Histogram, &want) {
		t.Fatal("empty capture retained stale fields or cleared histogram")
	}
	if err := SaveCaptureResult(ctx, tx, id, revision, 2, result); err != nil {
		t.Fatal(err)
	}
	exec(`DELETE FROM asset WHERE id=$1`, id)
	var retained bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM fork_asset_capture)
		OR EXISTS(SELECT FROM fork_asset_capture_region) OR EXISTS(SELECT FROM fork_asset_histogram)`).Scan(&retained); err != nil || retained {
		t.Fatalf("cascade failed: %v", err)
	}
}
