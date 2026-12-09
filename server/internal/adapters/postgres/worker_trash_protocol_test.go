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

// countedTrashConfig 计数真实完整配置读取，验证任务执行时没有缓存上一轮回收站策略。
type countedTrashConfig struct {
	source *application.ServerInfo
	calls  int
}

// WorkerTrashPolicy 在 ctx 下调用实际 ServerInfo 配置合并，返回类型化策略和存储错误。
func (c *countedTrashConfig) WorkerTrashPolicy(ctx context.Context) (ports.WorkerTrashPolicy, error) {
	c.calls++
	return c.source.WorkerTrashPolicy(ctx)
}

// observedTrashProducer 记录实际批次，只在明确 failBatch 注入与原版相同的端口错误。
type observedTrashProducer struct {
	source    *jobqueue.Background
	batches   []int
	failBatch int
}

// QueueWorkerAssetDeletes 记录 ids 长度后投递真实 Go BullMQ；输入列表不修改，非故障批不使用记录器模拟入队。
func (p *observedTrashProducer) QueueWorkerAssetDeletes(ctx context.Context, ids []string) error {
	p.batches = append(p.batches, len(ids))
	if p.failBatch > 0 && p.failBatch == len(p.batches) {
		return errors.New("trash fixture enqueue failure")
	}
	return p.source.QueueWorkerAssetDeletes(ctx, ids)
}

// TestWorkerTrashProtocolCase 从独立 Node 的 prepare 状态执行真实 Go SQL/配置/批量生产者，返回后由 Node 回读队列。
// 只允许专属 loopback 库及显式 isolated 标志；不得启动任何删除消费者或访问媒体。
func TestWorkerTrashProtocolCase(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_TRASH_REFERENCE")
	if dsn == "" || path == "" || os.Getenv("UNIMICH_WORKER_TRASH_PROTOCOL_TEST") != "isolated" {
		t.Skip("Run isolated worker trash harness")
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
			Name, Job, Zone, Now, AssetHash string
			FailBatch                       int
			Steps                           []struct {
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
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_TRASH_CASE"))
	if err != nil || reference.Kind != "original_worker_trash" || len(reference.Cases) != 14 || index < 0 || index >= len(reference.Cases) {
		t.Fatal("Invalid trash fixture selection")
	}
	fixture := reference.Cases[index]
	if len(fixture.Steps) != 2 {
		t.Fatal("Trash repeat step missing")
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
		reader := &countedTrashConfig{source: config}
		producer := &observedTrashProducer{source: background, batches: []int{}, failBatch: fixture.FailBatch}
		service := application.NewWorkerTrash(store, reader, producer, func() time.Time { return now })
		outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: fixture.Job, Queue: "backgroundTask"})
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
		if err := pool.QueryRow(ctx, `SELECT md5(COALESCE(jsonb_agg(to_jsonb(a) ORDER BY id)::text,'')) FROM asset a`).Scan(&hash); err != nil || hash != fixture.AssetHash {
			t.Fatalf("Task generator changed assets: %v", err)
		}
	}
}
