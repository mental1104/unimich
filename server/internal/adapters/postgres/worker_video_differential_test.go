package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/adapters/workerthumbnails"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// workerVideoRecordingRenderer 只记录实际调用，不替换工具输出或错误；用于独立核对三级回退的每一次原命令。
type workerVideoRecordingRenderer struct {
	actual   ports.WorkerVideoRenderer
	Commands []ports.WorkerVideoCommand
}

// RenderWorkerVideo 记录command后立即调用真实ffmpeg，每次成功/失败及文件都由实际工具决定。
func (s *workerVideoRecordingRenderer) RenderWorkerVideo(ctx context.Context, input, output string, command ports.WorkerVideoCommand) error {
	s.Commands = append(s.Commands, command)
	return s.actual.RenderWorkerVideo(ctx, input, output, command)
}

// TestWorkerVideoProtocolCase 在专属完整迁移库运行一个原场景，Node独立回读SQL/队列/实际编码文件与工具调用。
func TestWorkerVideoProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_VIDEO_TEST") != "isolated" {
		t.Skip("isolated video differential runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var ref struct {
		FfmpegPath, Now string
		Cases           []struct {
			Name, Job, Outcome, Error   string
			DatabaseError, HLS, Enabled bool
			Data                        json.RawMessage
			Interfaces                  ports.WorkerVideoInterfaces
		}
	}
	raw, err := os.ReadFile("/tmp/worker-video-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_VIDEO_CASE"))
	if err != nil || index < 0 || index >= len(ref.Cases) {
		t.Fatal("invalid video case")
	}
	f := ref.Cases[index]
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewIdentityStore(pool)
	info, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := workerthumbnails.NewVideoRenderer(ref.FfmpegPath)
	if err != nil {
		t.Fatal(err)
	}
	if index == 0 {
		observed, probeErr := (storage.WorkerVideoDevices{}).ProbeWorkerVideoInterfaces(ctx)
		if probeErr != nil || !reflect.DeepEqual(observed, f.Interfaces) {
			t.Fatalf("actual startup device probe=%#v error=%v want=%#v", observed, probeErr, f.Interfaces)
		}
		verifyWorkerVideoCancellation(t, actual)
	}
	renderer := &workerVideoRecordingRenderer{actual: actual, Commands: []ports.WorkerVideoCommand{}}
	paths, err := storage.NewWorkerMediaPaths("/tmp/unimich-worker-video-fixture/media")
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := jobqueue.NewWorkerVideoProducer("127.0.0.1:6379", "", "", 0, f.Enabled)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	cleanup, err := jobqueue.NewBackground("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup.Close()
	now, err := time.Parse(time.RFC3339Nano, ref.Now)
	if err != nil {
		t.Fatal(err)
	}
	handler := application.NewWorkerVideo(store, info, renderer, paths, storage.WorkerFileMigrationFiles{}, jobs, cleanup, f.Interfaces, f.HLS, func() time.Time { return now })
	outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Name: f.Job, Queue: "videoConversion", Data: f.Data})
	if string(outcome) != f.Outcome || (err != nil) != (f.Error != "") {
		t.Fatalf("%s outcome=%q error=%v want=%q %q", f.Name, outcome, err, f.Outcome, f.Error)
	}
	if f.DatabaseError {
		var pgerr *pgconn.PgError
		if !errors.As(err, &pgerr) || pgerr.Message != f.Error {
			t.Fatalf("database error %v want=%q", err, f.Error)
		}
	}
	attempts, encodeErr := json.Marshal(renderer.Commands)
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}
	if encodeErr = os.WriteFile("/tmp/worker-video-attempts.json", attempts, 0600); encodeErr != nil {
		t.Fatal(encodeErr)
	}
	t.Logf("real video case %d %s outcome=%q error=%v ffmpegCalls=%d", index, f.Name, outcome, err, len(renderer.Commands))
}

// verifyWorkerVideoCancellation 等真实循环ffmpeg写出文件后取消，等待进程退出并只删除本次临时目录；不伪造业务结果。
func verifyWorkerVideoCancellation(t *testing.T, renderer ports.WorkerVideoRenderer) {
	t.Helper()
	directory, err := os.MkdirTemp("", "unimich-worker-video-cancel-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(directory)
	output := filepath.Join(directory, "loop.mp4")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		finished <- renderer.RenderWorkerVideo(ctx, "/tmp/unimich-worker-video-fixture/media/upload/source.mp4", output, ports.WorkerVideoCommand{InputOptions: []string{"-stream_loop", "-1", "-re"}, OutputOptions: []string{"-c:v", "copy", "-an"}})
	}()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-finished:
			t.Fatalf("loop ffmpeg exited before cancellation: %v", err)
		case <-deadline.C:
			cancel()
			<-finished
			t.Fatal("loop ffmpeg did not produce a real file")
		case <-ticker.C:
			if info, statErr := os.Stat(output); statErr == nil && info.Size() > 0 {
				cancel()
				select {
				case err := <-finished:
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("ffmpeg cancel error=%v", err)
					}
					t.Log("actual looping ffmpeg cancelled after writing output; process waited and temporary output reclaimed")
					return
				case <-time.After(3 * time.Second):
					t.Fatal("cancelled ffmpeg did not exit")
				}
			}
		}
	}
}
