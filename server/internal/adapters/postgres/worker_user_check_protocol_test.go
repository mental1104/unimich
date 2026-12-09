package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

// countedUserDeleteConfig 计数真实完整配置读取，验证任务执行时没有缓存上一轮用户删除策略。
type countedUserDeleteConfig struct {
	source *application.ServerInfo
	calls  int
}

// WorkerUserDeleteDays 在 ctx 下调用实际 ServerInfo 配置合并，返回类型化策略和存储错误。
func (c *countedUserDeleteConfig) WorkerUserDeleteDays(ctx context.Context) (int, error) {
	c.calls++
	return c.source.WorkerUserDeleteDays(ctx)
}

// 专属测试 schema 的失败 view 每次 SELECT 抛同一消息；恢复后可独立回读未改变的用户原表。
const userCheckFailSetup = `CREATE OR REPLACE FUNCTION fixture_user_read_fail() RETURNS uuid LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'user check fixture query failure'; END $$;
ALTER TABLE "user" RENAME TO user_hidden;
CREATE VIEW "user" AS SELECT fixture_user_read_fail() AS id, now() - interval '100 years' AS "deletedAt";`
const userCheckFailRestore = `DROP VIEW "user"; ALTER TABLE user_hidden RENAME TO "user";`

// observedUserDeleteProducer 记录实际批次，只在明确 failBatch 注入与原版相同的端口错误。
type observedUserDeleteProducer struct {
	source    *jobqueue.Background
	batches   []int
	failBatch int
}

// QueueWorkerUserDeletes 记录 ids 长度后投递真实 Go BullMQ；输入列表不修改，非故障批不使用记录器模拟入队。
func (p *observedUserDeleteProducer) QueueWorkerUserDeletes(ctx context.Context, ids []string) error {
	p.batches = append(p.batches, len(ids))
	if p.failBatch > 0 && p.failBatch == len(p.batches) {
		return errors.New("user check fixture enqueue failure")
	}
	return p.source.QueueWorkerUserDeletes(ctx, ids)
}

// TestWorkerUserCheckProtocolCase 从独立 Node 的 prepare 状态执行真实 Go SQL/配置/批量生产者，返回后由 Node 回读队列。
// 只允许专属 loopback 库及显式 isolated 标志；不得启动任何删除消费者或访问媒体。
func TestWorkerUserCheckProtocolCase(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_USER_CHECK_REFERENCE")
	if dsn == "" || path == "" || os.Getenv("UNIMICH_WORKER_USER_CHECK_TEST") != "isolated" {
		t.Skip("Run isolated worker user check harness")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	cfg.MaxConns = 1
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
		Kind  string
		Cases []struct {
			Name, Job, Zone, Now, UserHash string
			QueryError, EnqueueError       bool
			Steps                          []struct {
				Config         json.RawMessage
				ConfigReads    int
				Batches        []int
				Outcome, Error string
			}
		}
	}
	if err = json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_USER_CHECK_CASE"))
	if err != nil || reference.Kind != "original_worker_user_check" || len(reference.Cases) != 12 || index < 0 || index >= len(reference.Cases) {
		t.Fatal("Invalid user check fixture selection")
	}
	fixture := reference.Cases[index]
	if len(fixture.Steps) != 2 {
		t.Fatal("UserCheck repeat step missing")
	}
	now, err := time.Parse(time.RFC3339Nano, fixture.Now)
	if err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation(fixture.Zone)
	if err != nil {
		t.Fatal(err)
	}
	now = now.In(zone)
	store := NewIdentityStore(pool)
	config, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	background, err := jobqueue.NewBackground("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer background.Close()
	for _, step := range fixture.Steps {
		if _, err := pool.Exec(ctx, `INSERT INTO system_metadata(key,value) VALUES('system-config',$1::jsonb) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, []byte(step.Config)); err != nil {
			t.Fatal(err)
		}
		reader := &countedUserDeleteConfig{source: config}
		producer := &observedUserDeleteProducer{source: background, batches: []int{}, failBatch: 0}
		if fixture.EnqueueError {
			producer.failBatch = 1
		}
		service := application.NewWorkerUserDeleteCheck(reader, store, producer, func() time.Time { return now })
		if fixture.QueryError {
			if _, err := pool.Exec(ctx, userCheckFailSetup); err != nil {
				t.Fatal(err)
			}
		}
		outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: "UserDeleteCheck", Queue: "backgroundTask"})
		if fixture.QueryError {
			if _, restoreErr := pool.Exec(ctx, userCheckFailRestore); restoreErr != nil {
				t.Fatal(restoreErr)
			}
		}
		message := ""
		if err != nil {
			message = err.Error()
		}
		if string(outcome) != step.Outcome || message != step.Error {
			t.Fatalf("%s result mismatch: %q %q, want %q %q", fixture.Name, outcome, message, step.Outcome, step.Error)
		}
		if reader.calls != step.ConfigReads || !reflect.DeepEqual(producer.batches, step.Batches) {
			t.Fatalf("%s batching/config mismatch: %v/%d, want %v/%d", fixture.Name, producer.batches, reader.calls, step.Batches, step.ConfigReads)
		}
		if pool.Stat().AcquiredConns() != 0 {
			t.Fatal("Early iterator return leaked database connection")
		}
		var hash string
		if err := pool.QueryRow(ctx, `SELECT md5(COALESCE(jsonb_agg(to_jsonb(a) ORDER BY id)::text,'')) FROM "user" a`).Scan(&hash); err != nil || hash != fixture.UserHash {
			t.Fatalf("Task generator changed assets: %v", err)
		}
	}
}
