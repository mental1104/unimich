package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/searchunicode"
)

// rawPairAsset 是纯合成关系夹具，不含文件字节或真实账号；时间保留原 JSON 的微秒输入。
type rawPairAsset struct {
	ID, OwnerID, Name, Path, Visibility, Type        string
	LibraryID, DeletedAt, StackID, Model, CapturedAt *string
	IsExternal, EditUpload                           bool
}

// rawPairStack 表示已有叠放或独立 SQL 回读的目标，不复用被测 sqlc 类型。
type rawPairStack struct{ ID, OwnerID, PrimaryAssetID string }

// rawPairScenario 限定一次可重复/并发的原方法调用与数据库初态。
type rawPairScenario struct {
	ID, AssetID, OwnerID string
	Assets               []rawPairAsset
	Stacks               []rawPairStack
	Concurrent           bool
	Anchors              []string
}

// rawPairMember 只回读资产归组，不用被测方法的返回值代替数据库核验。
type rawPairMember struct {
	ID      string
	StackID *string
}

// rawPairResult 对齐原方法的变化 ID、重复调用和全部关系终态。
type rawPairResult struct {
	ID      string
	Changed []string
	Repeat  string
	Assets  []rawPairMember
	Stacks  []rawPairStack
}

// rawPairBaseline 是冻结 TypeScript 实际查询输出，Unicode 规则单独对照同版 ICU。
type rawPairBaseline struct {
	ICU     string
	Cases   []rawPairResult
	Unicode struct {
		Names, Lower []string
		Indices      []int
	}
}

// rawPairTestPool 只接受显式专属 loopback 数据库，返回独立连接池并注册关闭。
func rawPairTestPool(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("UNIMICH_RAW_PAIR_DATABASE_URL")
	if dsn == "" {
		t.Skip("Run isolated raw pairing harness")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	cfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return ctx, pool
}

// resetRawPairFixture 仅对本轮空测试库执行固定 DDL，所有夹具值以绑定参数写入。
func resetRawPairFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, item rawPairScenario) {
	t.Helper()
	schema, err := os.ReadFile("/tmp/raw-pairing-schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}
	for _, asset := range item.Assets {
		_, err := pool.Exec(ctx, `INSERT INTO public.asset(id,"ownerId","originalFileName","originalPath","libraryId","isExternal",visibility,type,"deletedAt") VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9::text::timestamptz)`, asset.ID, asset.OwnerID, asset.Name, asset.Path, asset.LibraryID, asset.IsExternal, asset.Visibility, asset.Type, asset.DeletedAt)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO public.asset_exif("assetId",model,"dateTimeOriginal") VALUES($1,$2,$3::text::timestamptz)`, asset.ID, asset.Model, asset.CapturedAt); err != nil {
			t.Fatal(err)
		}
		if asset.EditUpload {
			if _, err := pool.Exec(ctx, `INSERT INTO public.fork_photo_edit_version VALUES($1,'upload')`, asset.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, stack := range item.Stacks {
		if _, err := pool.Exec(ctx, `INSERT INTO public.stack VALUES($1,$2,$3)`, stack.ID, stack.OwnerID, stack.PrimaryAssetID); err != nil {
			t.Fatal(err)
		}
	}
	for _, asset := range item.Assets {
		if asset.StackID != nil {
			if _, err := pool.Exec(ctx, `UPDATE public.asset SET "stackId"=$1 WHERE id=$2`, asset.StackID, asset.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// readRawPairState 独立回读所有资产/叠放，按数据库 ID 顺序保留 NULL 与成员关系。
func readRawPairState(t *testing.T, ctx context.Context, pool *pgxpool.Pool) ([]rawPairMember, []rawPairStack) {
	t.Helper()
	members := []rawPairMember{}
	stacks := []rawPairStack{}
	rows, err := pool.Query(ctx, `SELECT id,"stackId" FROM public.asset ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var member rawPairMember
		if err := rows.Scan(&member.ID, &member.StackID); err != nil {
			t.Fatal(err)
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	rows, err = pool.Query(ctx, `SELECT id,"ownerId","primaryAssetId" FROM public.stack ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var stack rawPairStack
		if err := rows.Scan(&stack.ID, &stack.OwnerID, &stack.PrimaryAssetID); err != nil {
			t.Fatal(err)
		}
		stacks = append(stacks, stack)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return members, stacks
}

// TestRawPairingAgainstTypeScript 在真实 PostgreSQL 上逐例重放原方法夹具，Unicode 直接对照 Node ICU 78.3。
func TestRawPairingAgainstTypeScript(t *testing.T) {
	ctx, pool := rawPairTestPool(t)
	source, err := os.ReadFile("/tmp/raw-pairing-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var input struct{ Cases []rawPairScenario }
	if err := json.Unmarshal(source, &input); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("/tmp/raw-pairing-original.json")
	if err != nil {
		t.Fatal(err)
	}
	var original rawPairBaseline
	if err := json.Unmarshal(data, &original); err != nil {
		t.Fatal(err)
	}
	if original.ICU != "78.3" || len(input.Cases) != len(original.Cases) || len(input.Cases) < 30 {
		t.Fatal("Incomplete original raw pairing baseline")
	}
	unicode := searchunicode.New("/tmp/unimich-search-unicode")
	lower, err := unicode.Lower(ctx, original.Unicode.Names)
	if err != nil || !reflect.DeepEqual(lower, original.Unicode.Lower) {
		t.Fatalf("Unicode lowercase differs: %v", err)
	}
	indices, err := unicode.SortedIndices(ctx, original.Unicode.Names)
	if err != nil || !reflect.DeepEqual(indices, original.Unicode.Indices) {
		t.Fatalf("Unicode collation differs: %v actual=%v original=%v", err, indices, original.Unicode.Indices)
	}
	store := postgres.NewRawPairingStore(pool, unicode)
	for i, item := range input.Cases {
		t.Run(item.ID, func(t *testing.T) {
			resetRawPairFixture(t, ctx, pool, item)
			actual := rawPairResult{ID: item.ID, Changed: []string{}}
			if item.Concurrent {
				type outcome struct {
					id  string
					err error
				}
				results := make(chan outcome, len(item.Anchors))
				for _, id := range item.Anchors {
					go func() { value, err := store.AutoStackRawPair(ctx, id, item.OwnerID); results <- outcome{value, err} }()
				}
				for range item.Anchors {
					result := <-results
					if result.err != nil {
						t.Fatal(result.err)
					}
					actual.Changed = append(actual.Changed, result.id)
				}
				sort.Strings(actual.Changed)
			} else {
				value, err := store.AutoStackRawPair(ctx, item.AssetID, item.OwnerID)
				if err != nil {
					t.Fatal(err)
				}
				actual.Changed = append(actual.Changed, value)
			}
			actual.Repeat, err = store.AutoStackRawPair(ctx, item.AssetID, item.OwnerID)
			if err != nil {
				t.Fatal(err)
			}
			actual.Assets, actual.Stacks = readRawPairState(t, ctx, pool)
			if !reflect.DeepEqual(actual, original.Cases[i]) {
				a, _ := json.Marshal(actual)
				b, _ := json.Marshal(original.Cases[i])
				t.Fatalf("Raw pairing differs:\nactual=%s\noriginal=%s", a, b)
			}
		})
	}
}

// TestRawPairingRollback 验证事务内失败和等待用户锁时取消，不留下半建叠放或改变资产引用。
func TestRawPairingRollback(t *testing.T) {
	ctx, pool := rawPairTestPool(t)
	data, err := os.ReadFile("/tmp/raw-pairing-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var input struct{ Cases []rawPairScenario }
	if err := json.Unmarshal(data, &input); err != nil {
		t.Fatal(err)
	}
	item := input.Cases[0]
	resetRawPairFixture(t, ctx, pool, item)
	beforeAssets, beforeStacks := readRawPairState(t, ctx, pool)
	_, err = pool.Exec(ctx, `CREATE OR REPLACE FUNCTION public.raw_pair_test_fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected assignment failure'; END $$;
 CREATE TRIGGER raw_pair_test_fail BEFORE UPDATE OF "stackId" ON public.asset FOR EACH ROW EXECUTE FUNCTION public.raw_pair_test_fail()`)
	if err != nil {
		t.Fatal(err)
	}
	store := postgres.NewRawPairingStore(pool, searchunicode.New("/tmp/unimich-search-unicode"))
	if _, err := store.AutoStackRawPair(ctx, item.AssetID, item.OwnerID); err == nil {
		t.Fatal("Injected database failure was ignored")
	}
	assets, stacks := readRawPairState(t, ctx, pool)
	if !reflect.DeepEqual(assets, beforeAssets) || !reflect.DeepEqual(stacks, beforeStacks) {
		t.Fatal("Failed transaction left partial stack changes")
	}
	resetRawPairFixture(t, ctx, pool, item)
	lock, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(context.Background())
	if _, err := lock.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('raw-pair:'||$1::text,0))`, item.OwnerID); err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := store.AutoStackRawPair(deadline, item.AssetID, item.OwnerID); err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Cancelled lock wait did not stop: %v", err)
	}
	assets, stacks = readRawPairState(t, ctx, pool)
	if !reflect.DeepEqual(assets, beforeAssets) || !reflect.DeepEqual(stacks, beforeStacks) {
		t.Fatal("Cancelled transaction changed stack relations")
	}
}
