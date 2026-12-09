package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"syscall"
	"testing"
	"time"
)

// storageTemplateFaultFiles 只注入明确的复制/删除边界故障，其他读写均执行真实生产适配。
type storageTemplateFaultFiles struct {
	storage.WorkerStorageTemplateFiles
	corrupt, unlinkFailure bool
	old                    string
}

// CopyWorkerFile 先真实复制，再按合成场景改变副本，验证原长度/SHA1 分支而不修改源内容。
func (f storageTemplateFaultFiles) CopyWorkerFile(ctx context.Context, old, next string) error {
	if err := f.WorkerStorageTemplateFiles.CopyWorkerFile(ctx, old, next); err != nil {
		return err
	}
	if f.corrupt {
		b, err := os.ReadFile(next)
		if err != nil {
			return err
		}
		for i := range b {
			b[i] = 'x'
		}
		return os.WriteFile(next, b, 0640)
	}
	return nil
}

// UnlinkWorkerFile 在指定合成旧源注入 EACCES，其余 unlink 保持实际文件行为。
func (f storageTemplateFaultFiles) UnlinkWorkerFile(ctx context.Context, path string) error {
	if f.unlinkFailure && path == f.old {
		return &os.PathError{Op: "unlink", Path: path, Err: syscall.EACCES}
	}
	return f.WorkerStorageTemplateFiles.UnlinkWorkerFile(ctx, path)
}

// TestWorkerStorageTemplateDifferential 在完整迁移隔离库运行一个真实主体；Node 独立回读 SQL/文件并逐步对照原服务。
func TestWorkerStorageTemplateDifferential(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_STORAGE_TEMPLATE_TEST") != "isolated" {
		t.Skip("isolated storage template runner required")
	}
	var input struct {
		Job                                   ports.QueuedJob
		Template, InitialTemplate, Old        string
		Corrupt, UnlinkFailure, Uninitialized bool
		Cleanup                               string
		Validate                              *string
	}
	raw, err := os.ReadFile("/tmp/worker-storage-template-input.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store, err := NewWorkerStorageTemplateStore(pool)
	if err != nil {
		t.Fatal(err)
	}
	config, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{MachineLearningEnabled: true, MachineLearningURL: "http://127.0.0.1:3003", LogLevel: "log"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := storage.NewWorkerStorageTemplateRenderer()
	if err != nil {
		t.Fatal(err)
	}
	files := storageTemplateFaultFiles{corrupt: input.Corrupt, unlinkFailure: input.UnlinkFailure, old: input.Old}
	paths, err := storage.NewWorkerMediaPaths("/tmp/unimich-worker-storage-template")
	if err != nil {
		t.Fatal(err)
	}
	handler := application.NewWorkerStorageTemplate(store, config, files, paths, renderer)
	if !input.Uninitialized {
		initial := input.Template
		if input.InitialTemplate != "" {
			initial = input.InitialTemplate
		}
		if err = handler.ConfigureWorkerStorageTemplate(ctx, initial); err != nil {
			t.Fatal(err)
		}
		if err = handler.ConfigureWorkerStorageTemplate(ctx, initial); err != nil {
			t.Fatal(err)
		}
		if input.InitialTemplate != "" {
			if err = handler.ConfigureWorkerStorageTemplate(ctx, input.Template); err != nil {
				t.Fatal(err)
			}
		}
	}
	outcome := ""
	if input.Validate != nil {
		err = handler.ValidateWorkerStorageTemplate(ctx, *input.Validate)
	} else if input.Cleanup != "" {
		err = handler.CleanupWorkerStorageTemplateAsset(ctx, input.Cleanup)
	} else {
		result, e := handler.HandleWorkerJob(ctx, input.Job)
		outcome = string(result)
		err = e
	}
	code, message := "", ""
	if err != nil {
		message = err.Error()
		var failure *pgconn.PgError
		if errors.As(err, &failure) {
			code = failure.Code
		}
	}
	encoded, err := json.Marshal(map[string]string{"outcome": outcome, "errorCode": code, "error": message})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("/tmp/worker-storage-template-result.json", encoded, 0600); err != nil {
		t.Fatal(err)
	}
}
