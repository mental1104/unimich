package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/adapters/workerworkflow"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/transport/httpapi"
	"github.com/mental1104/immich/server/internal/transport/socketio"
)

// workflowWorker 组合原生工作流、真实六宿主和插件同步；不启动HTTP监听或自动导入插件。
// 使用只供发布的Socket.IO适配，worker没有用户WebSocket登录入口。
type workflowWorker struct {
	body      *application.WorkerWorkflow
	importer  *application.WorkerWorkflowImport
	runtime   *workerworkflow.WorkerWorkflowRuntime
	releases  []func() error
	closeOnce sync.Once
	closeErr  error
}

// newWorkflowWorker 借用pool和已有background生产端，建立自有Redis发布/订阅与工作流生产连接。
// ctx控制连接与宿主寿命，clock仅用于本次启动的JWT；构造不会加载/执行插件或对外监听HTTP。
// 返回对象在消费者排空后Close，部分失败只回收自有资源。
func newWorkflowWorker(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, background *jobqueue.Background, clock func() time.Time) (result *workflowWorker, err error) {
	if pool == nil || background == nil || clock == nil {
		return nil, errors.New("workflow worker shared dependencies required")
	}
	w := &workflowWorker{}
	defer func() {
		if err != nil {
			err = errors.Join(err, w.Close())
		}
	}()
	store := postgres.NewIdentityStore(pool)
	media := postgres.NewWorkerMediaStore(pool, cfg.IphoneBackup)
	manual, err := jobqueue.NewManualJobs(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, background)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, manual.Close)
	sidecar, err := jobqueue.NewSidecar(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, sidecar.Close)
	sockets, err := socketio.New(ctx, cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, func(context.Context, *http.Request) (domain.Actor, error) {
		return domain.Actor{}, errors.New("worker has no websocket authentication endpoint")
	}, nil)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, sockets.Close)
	read := application.NewAssetRead(media, nil, media)
	update := application.NewAssetUpdate(media, sidecar, read, cfg.MediaLocation, sockets, manual)
	workflowJobs, err := jobqueue.NewWorkerOCRProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, workflowJobs.Close)
	workflowEvents := application.NewWorkerOCRWorkflowEvents(store, workflowJobs)
	albums := application.NewAlbums(postgres.NewAlbumStore(pool), media, sockets, jobqueue.NewWorkerWorkflowNotifications(manual))
	tags := application.NewTags(media, media, sidecar, workflowEvents)
	hosts := httpapi.NewWorkerWorkflowHosts(albums, tags, nil)
	w.runtime, err = workerworkflow.NewWorkerWorkflowRuntime(hosts, clock, func(message string) { slog.Debug("Workflow plugin log", "message", message) })
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, func() error {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		w.runtime.Close(cleanup)
		return nil
	})
	w.body = application.NewWorkerWorkflow(store, w.runtime, application.NewWorkerWorkflowAssets(update), workerDuplicateUUID)
	w.importer = application.NewWorkerWorkflowImport(store, storage.WorkerWorkflowFiles{})
	return w, nil
}

// StartPlugins 在原PluginSync→PluginLoad顺序执行；原单目录/单插件错误只记录，不回滚已导入记录。
// ctx控制锁、文件和WASM；坏WASM明确装载错误是已记录的原无限重试修正，不阻止其他有效插件。
func (w *workflowWorker) StartPlugins(ctx context.Context, core, external string, development, externalAllowed bool) error {
	for _, err := range w.importer.Sync(ctx, core, external, development, externalAllowed) {
		slog.Error("Workflow plugin sync failed", "error", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, err := range w.body.LoadWorkerWorkflowPlugins(ctx) {
		slog.Error("Workflow plugin load failed", "error", err)
	}
	return ctx.Err()
}

// Close 在实际任务退出后释放插件池与自有Redis资源；不关闭借用background/pool，不删除插件或资产。
func (w *workflowWorker) Close() error {
	w.closeOnce.Do(func() {
		for i := len(w.releases) - 1; i >= 0; i-- {
			w.closeErr = errors.Join(w.closeErr, w.releases[i]())
		}
	})
	return w.closeErr
}
