package postgres

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
)

// workerAuditSnapshot 表示每个表的剩余主键及实际提交的清理顺序，不以日志模拟删除完成。
type workerAuditSnapshot struct {
	Tables map[string][]int `json:"tables"`
	Trace  []string         `json:"trace"`
}

// readWorkerAuditSnapshot 在 ctx 下从专属 pool 查询固定 tables，失败使 t 终止当前场景。
// tables 由本地白名单提供，使用标识符编码避免将参考文件中的文本拼入 SQL。
func readWorkerAuditSnapshot(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tables []string) workerAuditSnapshot {
	t.Helper()
	result := workerAuditSnapshot{Tables: map[string][]int{}, Trace: []string{}}
	for _, table := range tables {
		ids := []int{}
		rows, err := pool.Query(ctx, "SELECT id FROM "+pgx.Identifier{table}.Sanitize()+" ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		result.Tables[table] = ids
	}
	rows, err := pool.Query(ctx, "SELECT name FROM worker_audit_trace ORDER BY sequence")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		result.Trace = append(result.Trace, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

// TestAuditCleanupAgainstTypeScript 验证全部 16 表、数据库时区/31 日边界、逐表错误和重复执行。
// 只接收专属 loopback 测试库；夹具 public.now()/search_path 不会应用于生产或默认配置。
func TestAuditCleanupAgainstTypeScript(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_AUDIT_REFERENCE")
	if dsn == "" || path == "" {
		t.Skip("Run isolated worker audit harness")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback worker database required")
	}
	cfg.MaxConns = 1 // SET 会话时区和固定测试时钟始终留在同一独立连接，生产用例不依赖该约束。
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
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
		Kind   string
		Tables []string
		Cases  []struct {
			Name, Setup string
			Steps       []struct {
				Outcome, Error string
				State          workerAuditSnapshot
			}
		}
	}
	if err = json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	tables := []string{"album_audit", "album_user_audit", "album_asset_audit", "asset_audit", "asset_face_audit", "asset_metadata_audit", "asset_edit_audit", "memory_audit", "memory_asset_audit", "partner_audit", "person_audit", "person_group_audit", "stack_audit", "user_audit", "user_metadata_audit", "asset_ocr_audit"}
	if reference.Kind != "original_worker_audit_cleanup" || len(reference.Cases) != 51 || !reflect.DeepEqual(reference.Tables, tables) {
		t.Fatal("Invalid original audit reference")
	}
	service := application.NewAuditCleanup(NewIdentityStore(pool))
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if _, err := pool.Exec(ctx, fixture.Setup); err != nil {
				t.Fatal(err)
			}
			if len(fixture.Steps) != 2 {
				t.Fatal("Audit repeat step missing")
			}
			for _, step := range fixture.Steps {
				outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: "AuditTableCleanup", Queue: "backgroundTask"})
				message := ""
				if err != nil {
					message = err.Error()
				}
				if string(outcome) != step.Outcome || message != step.Error {
					t.Fatalf("Audit result mismatch: %q %q, want %q %q", outcome, message, step.Outcome, step.Error)
				}
				if actual := readWorkerAuditSnapshot(t, ctx, pool, tables); !reflect.DeepEqual(actual, step.State) {
					t.Fatalf("Audit state mismatch: got %+v, want %+v", actual, step.State)
				}
			}
		})
	}
}
