package postgres

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
)

// TestWorkerMetadataEventsDifferential 只允许专属测试容器；执行真实五路事件及队列，不模拟监听者业务。
// t记录构造/IO失败，事件业务错误保存给独立Node客户端比较；先等待日期发现再关闭共享依赖。
func TestWorkerMetadataEventsDifferential(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_METADATA_EVENTS_TEST") != "isolated" {
		t.Skip("isolated metadata events runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var input struct {
		Asset                                               ports.WorkerMetadataAsset
		Source                                              json.RawMessage
		TimelineEnabled, ReferencesEnabled, TemplateEnabled bool
		Library, Root, Historical                           string
	}
	raw, err := os.ReadFile("/tmp/worker-metadata-events-input.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewIdentityStore(pool)
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	timelineQueue, err := jobqueue.NewTimelineDates(ctx, "127.0.0.1:6379", "", "", 0, client, input.TimelineEnabled)
	if err != nil {
		t.Fatal(err)
	}
	defer timelineQueue.Close()
	timeline := application.NewTimelineDates(ctx, NewWorkerMediaStore(pool, config.IphoneBackup{}), timelineQueue)
	defer timeline.Close()
	jobs, err := jobqueue.NewWorkerMetadataEventProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	referenceJobs, err := jobqueue.NewWorkerMetadataReferenceProducer("127.0.0.1:6379", "", "", 0, input.ReferencesEnabled)
	if err != nil {
		t.Fatal(err)
	}
	defer referenceJobs.Close()
	references, err := application.NewWorkerMetadataIphoneEvents(store, referenceJobs, input.ReferencesEnabled, input.Library, input.Root, input.Historical)
	if err != nil {
		t.Fatal(err)
	}
	defer references.Close()
	workflowJobs, err := jobqueue.NewWorkerOCRProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer workflowJobs.Close()
	workflow := application.NewWorkerOCRWorkflowEvents(store, workflowJobs)
	bus, err := events.NewConfigBus("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	notifications := application.NewWorkerMetadataNotifications(store, bus)
	events, err := application.NewWorkerMetadataEvents(store, jobs, timeline, references, notifications, workflow, input.TemplateEnabled)
	if err != nil {
		t.Fatal(err)
	}
	err = events.WorkerMetadataExtracted(ctx, input.Asset, input.Source)
	events.WaitForDiscovery()
	result := struct{ Error string }{}
	if err != nil {
		result.Error = err.Error()
	}
	raw, err = json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("/tmp/worker-metadata-events-result.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
}
