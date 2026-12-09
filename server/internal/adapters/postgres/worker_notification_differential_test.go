package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	emailadapter "github.com/mental1104/immich/server/internal/adapters/email"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
	"net/textproto"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// notificationProbe 只记录原依赖边界；故障仅注入明确指定的生产端口，所有正常业务调用真实适配器。
type notificationProbe struct {
	*WorkerNotificationStore
	info                      *application.ServerInfo
	producer                  *jobqueue.WorkerNotificationProducer
	pool                      *pgxpool.Pool
	failQueue, deleteOnConfig bool
}

// WorkerNotificationPolicy 在 ctx 下读实际共享配置；deleteOnConfig 模拟原二次读用户之间的真实软删除。
func (p *notificationProbe) WorkerNotificationPolicy(ctx context.Context, cached bool) (ports.WorkerNotificationPolicy, error) {
	if p.deleteOnConfig {
		if _, err := p.pool.Exec(ctx, `UPDATE "user" SET "deletedAt"=now()WHERE id='20000000-0000-4000-8000-000000000001'`); err != nil {
			return ports.WorkerNotificationPolicy{}, err
		}
	}
	return p.info.WorkerNotificationPolicy(ctx, cached)
}

// QueueWorkerNotificationMail 在 ctx 下真实提交 mail，指定故障时在原入队边界拒绝，不伪造队列行。
func (p *notificationProbe) QueueWorkerNotificationMail(ctx context.Context, mail ports.WorkerNotificationMail) error {
	if p.failQueue {
		return errors.New("notification fixture enqueue failure")
	}
	return p.producer.QueueWorkerNotificationMail(ctx, mail)
}

// TestWorkerNotificationProtocolCase 在专属隔离 PostgreSQL/Redis/SMTP 中对照原四主体的两次执行与持久化结果。
func TestWorkerNotificationProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_NOTIFICATION_TEST") != "isolated" {
		t.Skip("Run isolated notification harness")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	cfg.MaxConns = 4
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	raw, err := os.ReadFile("/tmp/worker-notification-original.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Cases []struct {
			Name, Job                              string
			Data                                   json.RawMessage
			FailQueue, DeleteOnConfig, Reconfigure bool
			Steps                                  []struct {
				Outcome, Error string
				State          json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 35 {
		t.Fatal("Incomplete notification reference")
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_NOTIFICATION_CASE"))
	if err != nil || index < 0 || index >= len(reference.Cases) {
		t.Fatal("Invalid notification case")
	}
	f := reference.Cases[index]
	store := NewWorkerNotificationStore(pool)
	info, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := jobqueue.NewWorkerNotificationProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	bus, err := events.NewConfigBus("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	probe := &notificationProbe{WorkerNotificationStore: store, info: info, producer: producer, pool: pool, failQueue: f.FailQueue, deleteOnConfig: f.DeleteOnConfig}
	handler := application.NewWorkerNotifications(probe, probe, &emailadapter.Templates{}, probe, bus, &emailadapter.SMTP{})
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	queue, err := bullmq.NewQueue("notifications", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	// canonical 保留完整 HTML/文本/参数和 JSON 数值类型，只有动态 SMTP MIME 字节由独立 Node 收件器另行解码核验。
	canonical := func(value any) any {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var value2 any
		if err := json.Unmarshal(raw, &value2); err != nil {
			t.Fatal(err)
		}
		return value2
	}
	for step, want := range f.Steps {
		outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "notifications", Name: f.Job, Data: f.Data})
		if string(outcome) != want.Outcome || (err != nil) != (want.Error != "") {
			t.Fatalf("Notification %s step %d outcome=%q err=%v want=%q %q", f.Name, step, outcome, err, want.Outcome, want.Error)
		}
		var smtpError *textproto.Error
		if f.Name == "mail-recipient-rejected-and-attachment-missing" && (!errors.As(err, &smtpError) || smtpError.Code != 550 || !strings.Contains(smtpError.Msg, "recipient rejected") || !strings.Contains(want.Error, "550 recipient rejected")) {
			t.Fatalf("SMTP recipient error must precede missing attachment: got=%v want=%q", err, want.Error)
		}
		if err != nil && (f.Name == "invite-local-failure" || f.Name == "invite-enqueue-failure") && configurationError(err) != want.Error {
			t.Fatalf("Notification error mismatch got=%q want=%q", configurationError(err), want.Error)
		}
		var notifications []byte
		if err := pool.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('id',id,'userId',"userId",'createdAt',to_char("createdAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'),'level',level,'type',type,'title',title,'description',description,'data',data)ORDER BY id),'[]'::jsonb)FROM notification`).Scan(&notifications); err != nil {
			t.Fatal(err)
		}
		jobs, err := queue.Jobs(ctx, 0, -1, true, bullmq.StateWaiting)
		if err != nil {
			t.Fatal(err)
		}
		items := []any{}
		for _, job := range jobs {
			opts := canonical(job.Opts).(map[string]any)
			items = append(items, map[string]any{"name": job.Name, "data": json.RawMessage(job.Data), "attempts": opts["attempts"], "removeOnComplete": opts["removeOnComplete"], "removeOnFail": false})
		}
		state := map[string]any{"notifications": json.RawMessage(notifications), "jobs": items}
		if !reflect.DeepEqual(canonical(state), canonical(want.State)) {
			t.Fatalf("Notification state mismatch %s step %d: %s", f.Name, step, notificationFirstDifference("state", canonical(state), canonical(want.State)))
		}
		if pool.Stat().AcquiredConns() != 0 {
			t.Fatal("Notification pool resource leak")
		}
		if step == 0 && f.Reconfigure {
			if _, err := pool.Exec(ctx, `UPDATE system_metadata SET value=jsonb_set(value,'{server,externalDomain}','"https://changed.example.test"'::jsonb)`); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("Notification %s matched two real SQL/Redis/SMTP executions", f.Name)
}

// notificationFirstDifference 仅为差分失败显示首个不同叶子，避免完整HTML淹没真实差异。
func notificationFirstDifference(path string, a, b any) string {
	if reflect.DeepEqual(a, b) {
		return ""
	}
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if ok {
			for key, value := range av {
				if diff := notificationFirstDifference(path+"."+key, value, bv[key]); diff != "" {
					return diff
				}
			}
		}
	case []any:
		bv, ok := b.([]any)
		if ok && len(av) == len(bv) {
			for i, value := range av {
				if diff := notificationFirstDifference(path+"["+strconv.Itoa(i)+"]", value, bv[i]); diff != "" {
					return diff
				}
			}
		}
	}
	ar, _ := json.Marshal(a)
	br, _ := json.Marshal(b)
	as, bs := string(ar), string(br)
	position := 0
	for position < len(as) && position < len(bs) && as[position] == bs[position] {
		position++
	}
	start := position - 60
	if start < 0 {
		start = 0
	}
	ae, be := position+140, position+140
	if ae > len(as) {
		ae = len(as)
	}
	if be > len(bs) {
		be = len(bs)
	}
	return path + " at " + strconv.Itoa(position) + " got=" + as[start:ae] + " want=" + bs[start:be]
}
