package postgres

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // 隔离 Alpine 也使用 IANA 时区，保留日历减天的 DST 行为。

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
)

// maintenanceSnapshot 表示独立查询的通知和配额终态；bigint 用字符串保留完整精度。
type maintenanceSnapshot struct {
	Notifications []int    `json:"notifications"`
	Challenges    []int    `json:"challenges"`
	Tags          []int    `json:"tags"`
	Closures      [][2]int `json:"closures"`
	Memories      []int    `json:"memories"`
	MemoryAssets  [][2]int `json:"memoryAssets"`
	Users         []struct {
		ID        string `json:"id"`
		Usage     string `json:"usage"`
		UpdatedAt string `json:"updatedAt"`
	} `json:"users"`
}

// readMaintenanceSnapshot 在 ctx 下从专属库 pool 独立读取已提交状态；查询失败使 t 立即失败。
func readMaintenanceSnapshot(t *testing.T, ctx context.Context, pool *pgxpool.Pool) maintenanceSnapshot {
	t.Helper()
	// 在数据库内生成与 Node 相同的 ISO 毫秒字符串，不让语言时区格式差异掩盖真实更新时间。
	var raw []byte
	err := pool.QueryRow(ctx, `SELECT json_build_object(
'notifications',COALESCE((SELECT json_agg(id ORDER BY id) FROM notification),'[]'::json),
'challenges',COALESCE((SELECT json_agg(id ORDER BY id) FROM auth_challenge),'[]'::json),
'tags',COALESCE((SELECT json_agg(id ORDER BY id) FROM tag),'[]'::json),
'closures',COALESCE((SELECT json_agg(json_build_array(id_ancestor,id_descendant) ORDER BY id_ancestor,id_descendant) FROM tag_closure),'[]'::json),
'memories',COALESCE((SELECT json_agg(id ORDER BY id) FROM memory),'[]'::json),
'memoryAssets',COALESCE((SELECT json_agg(json_build_array("memoriesId","assetId") ORDER BY "memoriesId","assetId") FROM memory_asset),'[]'::json),
'users',COALESCE((SELECT json_agg(v ORDER BY id) FROM (SELECT id,"quotaUsageInBytes"::text AS usage,to_char("updatedAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS "updatedAt" FROM "user") v),'[]'::json))`).Scan(&raw)
	if err != nil {
		t.Fatal(err)
	}
	var result maintenanceSnapshot
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// TestBackgroundMaintenanceAgainstTypeScript 对照冻结原服务/仓库的边界、DST、重复执行及事务失败。
// 仅允许专属 loopback 测试库与显式原版证据；用实际自动提交验证多语句部分成功，宿主夹具最终销毁测试库。
func TestBackgroundMaintenanceAgainstTypeScript(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_MAINTENANCE_REFERENCE")
	if dsn == "" || path == "" {
		t.Skip("Run isolated worker maintenance harness")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback worker test database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Kind  string `json:"kind"`
		Cases []struct {
			Name, Zone, Now, Setup string
			Steps                  []struct {
				Name, Outcome, Error string
				State                maintenanceSnapshot
			}
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.Kind != "original_worker_maintenance" || len(reference.Cases) != 21 {
		t.Fatal("Invalid original maintenance reference")
	}
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if _, err = pool.Exec(ctx, fixture.Setup); err != nil {
				t.Fatal(err)
			}
			store := NewIdentityStore(pool)
			now, err := time.Parse(time.RFC3339Nano, fixture.Now)
			if err != nil {
				t.Fatal(err)
			}
			zone, err := time.LoadLocation(fixture.Zone)
			if err != nil {
				t.Fatal(err)
			}
			now = now.In(zone)
			service := application.NewBackgroundMaintenance(store, store, func() time.Time { return now })
			for _, step := range fixture.Steps {
				// 使用真实自动提交；MemoryCleanup 第二步失败时，第一步的写入必须仍可见。
				outcome, runErr := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: step.Name, Queue: "backgroundTask"})
				message := ""
				if runErr != nil {
					message = runErr.Error()
				}
				if string(outcome) != step.Outcome || message != step.Error {
					t.Fatalf("%s result mismatch: %q %q, want %q %q", step.Name, outcome, message, step.Outcome, step.Error)
				}
				if actual := readMaintenanceSnapshot(t, ctx, pool); !reflect.DeepEqual(actual, step.State) {
					t.Fatalf("%s state mismatch: got %+v, want %+v", step.Name, actual, step.State)
				}
			}
		})
	}
}
