package postgres

import (
	"context"
	"crypto/sha1"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"os"
	"reflect"
	"regexp"
	"sort"
	"testing"
	"time"
)

// TestPhotoEditStoreDatabase 在显式配置且已独立核验的空隔离库验证真实版本适配器。
// 所有1970合成行都在同一回滚事务中，不生成文件、不启动worker或模型，不代表HTTP验收完成。
func TestPhotoEditStoreDatabase(t *testing.T) {
	dsn, project := os.Getenv("UNIMICH_PHOTO_EDIT_TEST_DATABASE_URL"), os.Getenv("UNIMICH_PHOTO_EDIT_TEST_PROJECT")
	if dsn == "" {
		t.Skip("owned compatibility database not configured")
	}
	if !regexp.MustCompile(`^immich-contract-[a-f0-9]{10}$`).MatchString(project) {
		t.Fatal("owned project identity required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal("owned database connection failed")
	}
	defer pool.Close()
	var database, application, owner string
	var assets, versions int
	if e = pool.QueryRow(ctx, `SELECT current_database(),current_setting('application_name'),(SELECT count(*)FROM asset),(SELECT count(*)FROM fork_photo_edit_version),(SELECT id::text FROM "user"WHERE "isAdmin" LIMIT 1)`).Scan(&database, &application, &assets, &versions, &owner); e != nil || database != "immich" || application != project || assets != 0 || versions != 0 || owner == "" {
		t.Fatal("empty owned database preconditions not established")
	}
	tx, e := pool.Begin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback(context.Background())
	store := &MediaStore{pool: pool, q: sqlcgen.New(tx)}
	foreign := domain.NewFutoUUID()
	ids := make([]string, 6)
	stamp := time.Date(1970, 1, 2, 0, 0, 0, 0, time.UTC)
	// 真实源行区分时间线、归档、锁定、已删除、视频和隐藏；项目查询沿用原历史规则，不额外按媒体类型过滤。
	for n := range ids {
		id := domain.NewFutoUUID()
		ids[n] = id
		sum := sha1.Sum([]byte(id))
		visibility := []string{"timeline", "archive", "locked", "timeline", "timeline", "hidden"}[n]
		kind := "IMAGE"
		if n == 4 {
			kind = "VIDEO"
		}
		var deleted *time.Time
		if n == 3 {
			deleted = &stamp
		}
		if _, e = tx.Exec(ctx, `INSERT INTO asset(id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm",visibility,"deletedAt")VALUES($1,$2,$3,$8,'source1970.jpg',$4,$4,$4,$5,'sha1',$6,$7)`, id, owner, kind, stamp, sum[:], visibility, deleted, "/data/photo-edit-store1970/"+id); e != nil {
			t.Fatal(e)
		}
	}
	var main domain.PhotoEditVersion
	for n, id := range append(append([]string{}, ids...), domain.NewFutoUUID()) {
		input := domain.PhotoEditVersion{ID: domain.NewFutoUUID(), OwnerID: owner, AssetID: id, AssetName: "saved-source1970.jpg", Kind: "upload", Filename: "edited1970.png", Extension: "png", Note: "Synthetic 1970"}
		row, err := store.CreatePhotoEditVersion(ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		if row.State != "pending" || row.CommittedAt != nil || row.ParentID != nil || row.Editor != nil || row.OwnerID != owner {
			t.Fatal("original defaults or nullable fields changed")
		}
		created := stamp.Add(time.Duration(n) * time.Second)
		if _, e = tx.Exec(ctx, `UPDATE fork_photo_edit_version SET "createdAt"=$2 WHERE id=$1`, row.ID, created); e != nil {
			t.Fatal(e)
		}
		if n == 0 {
			main = row
		}
	}
	// 同一源下外来所有者的版本和孤立源版本不能泄露到项目列表；历史版本本身仍可精确读取。
	child := main
	child.ID = domain.NewFutoUUID()
	child.ParentID = &main.ID
	child.Kind = "codex"
	child.Filename = "codex-preview.jpg"
	child.Extension = "jpg"
	child, e = store.CreatePhotoEditVersion(ctx, child)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec(ctx, `UPDATE fork_photo_edit_version SET "createdAt"=$2 WHERE id=ANY($1::uuid[])`, []string{main.ID, child.ID}, stamp.Add(10*time.Second)); e != nil {
		t.Fatal(e)
	}
	outsider := main
	outsider.ID = domain.NewFutoUUID()
	outsider.OwnerID = foreign
	if _, e = store.CreatePhotoEditVersion(ctx, outsider); e != nil {
		t.Fatal(e)
	}
	rows, e := store.PhotoEditVersions(ctx, owner, ids[0])
	if e != nil {
		t.Fatal(e)
	}
	ordered := []string{main.ID, child.ID}
	sort.Strings(ordered)
	if len(rows) != 2 || rows[0].ID != ordered[0] || rows[1].ID != ordered[1] {
		t.Fatal("owner boundary or deterministic creation ordering changed")
	}
	if _, e = store.PhotoEditVersion(ctx, foreign, ids[0], main.ID); !errors.Is(e, ports.ErrNotFound) {
		t.Fatal("foreign version lookup was not isolated")
	}
	if _, e = store.PhotoEditVersion(ctx, owner, ids[1], main.ID); !errors.Is(e, ports.ErrNotFound) {
		t.Fatal("source version lookup was not isolated")
	}
	if _, e = tx.Exec(ctx, `UPDATE asset SET "originalFileName"='renamed1970.jpg' WHERE id=$1`, ids[0]); e != nil {
		t.Fatal(e)
	}
	projects, e := store.PhotoEditProjects(ctx, owner)
	if e != nil {
		t.Fatal(e)
	}
	if len(projects) != 3 || projects[0].AssetID != ids[0] || projects[0].AssetName != "renamed1970.jpg" || projects[1].AssetID != ids[4] || projects[2].AssetID != ids[1] {
		t.Fatal("project scope, latest version, current filename or archive ordering changed")
	}
	ready, e := store.SetPhotoEditVersionState(ctx, main.ID, "ready")
	if e != nil || ready.State != "ready" {
		t.Fatal("version state not persisted")
	}
	committed, e := store.CommitPhotoEditVersion(ctx, main.ID, stamp)
	if e != nil || committed.CommittedAt == nil || !committed.CommittedAt.Equal(stamp) {
		t.Fatal("commit timestamp not persisted")
	}
	if _, e = tx.Exec(ctx, `DELETE FROM asset WHERE id=$1`, ids[0]); e != nil {
		t.Fatal(e)
	}
	retained, e := store.PhotoEditVersions(ctx, owner, ids[0])
	if e != nil || len(retained) != 2 {
		t.Fatal("source deletion unexpectedly deleted workbench history")
	}
	projects, e = store.PhotoEditProjects(ctx, owner)
	if e != nil || len(projects) != 2 {
		t.Fatal("deleted source remained in project index")
	}
	missing, e := store.PhotoEditVersions(ctx, foreign, domain.NewFutoUUID())
	if e != nil || missing == nil || len(missing) != 0 {
		t.Fatal("empty history must be a non-null empty list")
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if _, e = store.PhotoEditProjects(cancelled, owner); !errors.Is(e, context.Canceled) {
		t.Fatal("query did not honor context cancellation")
	}
	if e = tx.Rollback(ctx); e != nil {
		t.Fatal(e)
	}
	var remaining []int
	if e = pool.QueryRow(ctx, `SELECT ARRAY[(SELECT count(*)::int FROM asset),(SELECT count(*)::int FROM fork_photo_edit_version)]`).Scan(&remaining); e != nil || !reflect.DeepEqual(remaining, []int{0, 0}) {
		t.Fatal("transaction fixture was not fully removed")
	}
}
