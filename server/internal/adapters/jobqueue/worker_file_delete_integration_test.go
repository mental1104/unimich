//go:build unix

package jobqueue_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
)

// TestWorkerFileDeleteRealQueue 仅在专属隔离栈处理 Node 入队的三次删除，核验真实文件及取消后消费者退出。
// t 使用非 root、私有 loopback、合成目录；队列只含夹具任务，不装配生产 backgroundTask。
func TestWorkerFileDeleteRealQueue(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_FILE_DELETE_QUEUE_TEST") != "isolated" {
		t.Skip("Run isolated file deletion queue harness")
	}
	if os.Getuid() == 0 {
		t.Fatal("Non-root fixture required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	root := "/tmp/unimich-file-delete-queue"
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root) // 只清理由本测试独占创建的固定合成目录。
	for _, name := range []string{"one.txt", "two.txt", "keep.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "directory"), 0700); err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", ContextTimeoutEnabled: true})
	defer client.Close()
	service := application.NewWorkerFileDelete(storage.WorkerFiles{})
	// 使用真实消费者，仅把领域 success 转为原 JobRun 的 void 返回；不伪造队列状态。
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: "127.0.0.1:6379", Queue: "backgroundTask", ShutdownGrace: time.Second}, func(jobCtx context.Context, job ports.QueuedJob) error {
		outcome, err := service.HandleWorkerJob(jobCtx, job)
		if err == nil && outcome != domain.WorkerJobSuccess {
			return errors.New("unexpected file deletion outcome")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- consumer.Run(runCtx) }()
	defer func() {
		stop()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("Consumer shutdown failed: %v", err)
		}
	}()
	if err := client.Set(ctx, "unimich-file-delete-ready", "1", 0).Err(); err != nil {
		t.Fatal(err)
	}
	// Node 完成独立 completed/attempts/returnvalue 检查后发信号，文件检查不依赖固定等待。
	for {
		value, err := client.Get(ctx, "unimich-file-delete-checked").Result()
		if err == nil && value == "1" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("Independent Node check timed out")
		case <-time.After(25 * time.Millisecond):
		}
	}
	for _, name := range []string{"one.txt", "two.txt"} {
		if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("File still exists: %s %v", name, err)
		}
	}
	if value, err := os.ReadFile(filepath.Join(root, "keep.txt")); err != nil || string(value) != "keep.txt" {
		t.Fatalf("Sentinel changed: %v", err)
	}
	if info, err := os.Stat(filepath.Join(root, "directory")); err != nil || !info.IsDir() {
		t.Fatalf("Directory removed: %v", err)
	}
}
