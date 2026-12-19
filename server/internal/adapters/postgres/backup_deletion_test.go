package postgres

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"os"
	"testing"
)

func TestPermanentBackupDeletion(t *testing.T) {
	if os.Getenv("UNIMICH_REMEMBER_TEST") != "isolated" {
		t.Skip("requires empty remember_test")
	}
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, e := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=remember_test")
	check(e)
	defer p.Close()
	exec := func(q string) { t.Helper(); _, err := p.Exec(ctx, q); check(err) }
	exec(`CREATE TYPE assets_status_enum AS ENUM('active','trashed','deleted');
 CREATE TABLE user_metadata("userId" uuid,key text,value jsonb,primary key("userId",key));
 CREATE TABLE stack(id uuid,"ownerId" uuid,"primaryAssetId" uuid);
 CREATE TABLE asset(id uuid primary key,"ownerId" uuid,"deletedAt" timestamptz,status assets_status_enum default 'active',"stackId" uuid,visibility text,"createdAt" timestamptz,"libraryId" uuid,"duplicateId" uuid,checksum bytea,"contentChecksum" bytea,"backupChecksum" bytea,"clientChecksum" bytea);
 CREATE TABLE asset_metadata("assetId" uuid,key text,value jsonb);
 INSERT INTO asset(id,"ownerId",checksum) SELECT ('00000000-0000-0000-0000-00000000000'||n)::uuid,'00000000-0000-0000-0000-000000000010',decode(repeat('ab',20),'hex') FROM generate_series(1,2)n;
 INSERT INTO asset_metadata VALUES('00000000-0000-0000-0000-000000000001','mobile-app','{"iCloudId":"example"}'),('00000000-0000-0000-0000-000000000002','remmich-backup-icloud-test','{"metadata":{"iCloudId":"second"}}')`)
	s := &MediaStore{pool: p, q: sqlcgen.New(p)}
	owner := "00000000-0000-0000-0000-000000000010"
	first := []string{"00000000-0000-0000-0000-000000000001"}
	check(s.TrashAssets(ctx, owner, first, false))
	check(s.TrashAssets(ctx, owner, first, false))
	_, e = s.EmptyTrash(ctx, owner)
	check(e)
	check(s.TrashDuplicateAssets(ctx, owner, []string{"00000000-0000-0000-0000-000000000002"}, true))
	exec("DELETE FROM asset_metadata; DELETE FROM asset")
	tokens, e := s.BackupDeletions(ctx, owner)
	check(e)
	if len(tokens) != 3 || tokens[1] != "c:50d858e0985ecc7f60418aaf0cc5ab587f42c2570a884095a9e8ccacd0f6545c" || tokens[2] != "f:q6urq6urq6urq6urq6urq6urq6s=" {
		t.Fatalf("wrong tokens %v", tokens)
	}
	other, e := s.BackupDeletions(ctx, first[0])
	check(e)
	if len(other) != 0 {
		t.Fatal("cross-account leak")
	}
}
