package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
)

// TestWorkerMetadataFacesDifferential 仅接受隔离入口；读取原服务生成的合成快照并执行真实PG/队列导入。
// t接收测试失败；结果交由独立Node客户端回读比较，不在Go内重写参考算法。
func TestWorkerMetadataFacesDifferential(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_METADATA_FACES_TEST") != "isolated" {
		t.Skip("isolated metadata faces runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var input struct {
		Asset ports.WorkerMetadataFaceAsset
		Tags  json.RawMessage
	}
	raw, err := os.ReadFile("/tmp/worker-metadata-faces-input.json")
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
	jobs, err := jobqueue.NewWorkerThumbnailsProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	sequence := 1000
	// uuid只固定测试随机源，人物/脸的创建、失败及队列均使用实际实现。
	uuid := func() (string, error) { sequence++; return fmt.Sprintf("40000000-0000-4000-8000-%012d", sequence), nil }
	service := application.NewWorkerMetadataFaces(NewIdentityStore(pool), jobs, uuid)
	err = service.Apply(ctx, input.Asset, input.Tags)
	result := struct {
		Error string
		UUIDs int
	}{UUIDs: sequence - 1000}
	if err != nil {
		result.Error = err.Error()
	}
	raw, err = json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("/tmp/worker-metadata-faces-result.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
}
