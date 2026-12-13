package postgres

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
)

// 复用 TestPhotoOriginalOwnedDatabase 的空库门禁、版本表和内容对象。
func testGeoFillOriginal(t *testing.T, ctx context.Context, s *MediaStore, old, next domain.ContentBinding) {
	run := func(statement string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	owner, asset, batch, operation := domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID()
	run(`INSERT INTO "user"(id,"quotaUsageInBytes","quotaSizeInBytes")VALUES($1,$2,$2)`, owner, old.Evidence.Size)
	run(`INSERT INTO asset(id,"ownerId",checksum,"originalPath","originalFileName","isEdited")VALUES($1,$2,$3,'/synthetic/gps-old.jpg','camera.jpg',true)`, asset, owner, old.Evidence.FileSHA1)
	run(`INSERT INTO asset_edit("assetId") VALUES($1)`, asset)
	run(`INSERT INTO asset_exif("assetId","dateTimeOriginal",iso) VALUES($1,'2015-06-07 12:13:14+00',400)`, asset)
	if err := s.ConfirmGeoFill(ctx, owner, batch, []string{asset}, -3.55, 100.125, domain.GeodataLocation{}); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{owner, domain.NewFutoUUID()}, {domain.NewFutoUUID(), batch}} {
		if _, err := s.ReadGeoFillOriginal(ctx, pair[0], asset, pair[1], operation); err == nil {
			t.Fatal("Accepted wrong owner or batch")
		}
	}
	state, err := s.ReadGeoFillOriginal(ctx, owner, asset, batch, operation)
	if err != nil || state.Embedded || state.Revision != 0 || state.Latitude != -3.55 || state.Longitude != 100.125 || !bytes.Equal(state.SHA1, old.Evidence.FileSHA1) {
		t.Fatal("Mismatched source", err)
	}
	state.SHA256 = old.Evidence.FileSHA256
	row, err := s.q.AssetDetail(ctx, asset)
	if err != nil {
		t.Fatal(err)
	}
	source := assetReadModel(row)
	if err = s.PreservePhotoEditOriginal(ctx, source, old, state.SourceVersion); err != nil {
		t.Fatal(err)
	}
	commit := func() error { return s.CommitGeoFillOriginal(ctx, source, state, next, "/synthetic/gps-new.jpg") }
	reject := func(want string) {
		t.Helper()
		err := commit()
		var f *domain.Fault
		if !errors.As(err, &f) || f.Kind != domain.Conflict || f.Message != want {
			t.Fatal("Expected conflict", want, err)
		}
	}
	reject("Quota has been exceeded")
	if check, e := s.ReadGeoFillOriginal(ctx, owner, asset, batch, operation); e != nil || check.Embedded || check.Revision != 0 {
		t.Fatal("Failed commit published location", e)
	}
	run(`UPDATE "user" SET "quotaSizeInBytes"=NULL WHERE id=$1`, owner)
	run(`UPDATE asset_exif SET latitude=1 WHERE "assetId"=$1`, asset)
	reject("Confirmed location or original version changed")
	run(`UPDATE asset_exif SET latitude=-3.55, "lockedProperties"=ARRAY['fork.geo-fill','longitude'] WHERE "assetId"=$1`, asset)
	reject("Confirmed location or original version changed")
	run(`UPDATE asset_exif SET "lockedProperties"=ARRAY['fork.geo-fill'] WHERE "assetId"=$1`, asset)
	if err = s.UndoGeoFill(ctx, owner, batch, []string{asset}); err != nil {
		t.Fatal(err)
	}
	reject("Confirmed location or original version changed")
	if err = s.ConfirmGeoFill(ctx, owner, batch, []string{asset}, -3.55, 100.125, domain.GeodataLocation{}); err != nil {
		t.Fatal(err)
	}
	if err = commit(); err != nil {
		t.Fatal(err)
	}
	if err = commit(); err != nil {
		t.Fatal("Replay", err)
	}
	check, err := s.ReadGeoFillOriginal(ctx, owner, asset, batch, operation)
	if err != nil || !check.Embedded || check.Revision != 2 || !bytes.Equal(check.SHA256, next.Evidence.FileSHA256) {
		t.Fatal("Missing embedded version", err)
	}
	if err = s.UndoGeoFill(ctx, owner, batch, []string{asset}); err == nil {
		t.Fatal("Undo bypassed published version")
	}
	var valid bool
	err = s.pool.QueryRow(ctx, `SELECT a."originalFileName"='camera.jpg' AND a."isEdited" AND a."backupOriginalPath"='/synthetic/gps-old.jpg'
 AND e."dateTimeOriginal"='2015-06-07 12:13:14+00' AND e."timeZone" IS NULL AND a."fileCreatedAt"=$2
 AND EXISTS(SELECT FROM asset_edit WHERE "assetId"=a.id)
 AND EXISTS(SELECT FROM fork_asset_version WHERE "assetId"=a.id AND revision=1 AND NOT current AND "fileSHA256"=$3)
 FROM asset a JOIN asset_exif e ON e."assetId"=a.id WHERE a.id=$1`, asset, source.FileCreatedAt, old.Evidence.FileSHA256).Scan(&valid)
	if err != nil || !valid {
		t.Fatal("Lost original, capture time or edits", err)
	}
	row, err = s.q.AssetDetail(ctx, asset)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ReplacePhotoEditOriginal(ctx, assetReadModel(row), domain.NewFutoUUID(), 2, old, "other.jpg", "/synthetic/other.jpg", row.UpdateId); err != nil {
		t.Fatal(err)
	}
	err = s.pool.QueryRow(ctx, `SELECT latitude IS NULL AND longitude IS NULL AND "lockedProperties" IS NULL
 AND NOT EXISTS(SELECT 1 FROM asset_metadata WHERE "assetId"=$1 AND key='fork.geo-fill')
 FROM asset_exif WHERE "assetId"=$1`, asset).Scan(&valid)
	if err != nil || !valid {
		t.Fatal("Workbench replacement inherited previous GPS or date lock", err)
	}
	if err = commit(); err == nil {
		t.Fatal("Old GPS operation accepted after workbench replacement")
	}
}
