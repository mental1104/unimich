package app

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/backup"
	emailadapter "github.com/mental1104/immich/server/internal/adapters/email"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/globmatch"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
)

// managementWorker 为Library/通知/数据库备份/完整性检查组合真实依赖，不创建角色调度或消费者。
// Library规则从明确options传入；三个需领导锁的调度仍由完整角色配置生命周期接线。
type managementWorker struct {
	library        *application.WorkerLibrary
	libraryFiles   *storage.WorkerLibraryFiles
	libraryMatcher *globmatch.WorkerLibraryMatcher
	libraryJobs    *jobqueue.WorkerLibraryProducer
	notifications  *application.WorkerNotifications
	backup         *application.WorkerDatabaseBackup
	backupStore    *postgres.WorkerDatabaseBackupStore
	integrity      *application.WorkerIntegrity
	integrityJobs  *jobqueue.WorkerIntegrityProducer
	releases       []func() error
	closeOnce      sync.Once
	closeErr       error
}

// newManagementWorker 借用共享pool/policy/bus，按cfg的原安装身份/媒体根/PG连接构造四个完整业务组。
// ctx只控制构造取消；clock供实际备份命名与完整性预算。构造不扫描目录、发送邮件、导出数据库或启动cron。
// 成功对象须在任务与监听排空后Close；部分失败逆序回收自有媒体句柄和生产端。
func newManagementWorker(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, policy *application.ServerInfo, bus *events.ConfigBus, options ports.WorkerLibraryOptions, clock func() time.Time) (result *managementWorker, err error) {
	if pool == nil || policy == nil || bus == nil || clock == nil {
		return nil, errors.New("management worker shared dependencies required")
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	w := &managementWorker{}
	defer func() {
		if err != nil {
			err = errors.Join(err, w.Close())
		}
	}()
	store := postgres.NewIdentityStore(pool)
	media := postgres.NewWorkerMediaStore(pool, cfg.IphoneBackup)
	files, err := storage.NewMediaFiles(cfg.MediaLocation, media)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, files.Close)
	w.libraryMatcher, err = globmatch.NewWorkerLibraryMatcher()
	if err != nil {
		return nil, err
	}
	w.libraryFiles = storage.NewWorkerLibraryFiles(files, w.libraryMatcher)
	w.libraryJobs, err = jobqueue.NewWorkerLibraryProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.libraryJobs.Close)
	libraryEvents := application.NewWorkerLibraryAssetEvents(store, w.libraryJobs)
	w.library = application.NewWorkerLibrary(store, w.libraryFiles, w.libraryMatcher, w.libraryJobs, libraryEvents, options, cfg.IphoneBackup.Library, clock)
	notificationJobs, err := jobqueue.NewWorkerNotificationProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, notificationJobs.Close)
	w.notifications = application.NewWorkerNotifications(postgres.NewWorkerNotificationStore(pool), policy, &emailadapter.Templates{}, notificationJobs, bus, &emailadapter.SMTP{})
	w.backupStore = postgres.NewWorkerDatabaseBackupStore(pool)
	backupFiles := storage.NewWorkerDatabaseBackupFiles(files)
	dump := backup.NewWorkerDatabaseDump(ports.WorkerDatabaseBackupConnection{Host: cfg.DBHost, Port: cfg.DBPort, Username: cfg.DBUser, Password: cfg.DBPassword, Database: cfg.DBName}, w.backupStore, backupFiles, cfg.MediaLocation, clock)
	w.backup = application.NewWorkerDatabaseBackup(dump, policy, backupFiles)
	w.integrityJobs, err = jobqueue.NewWorkerIntegrityProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.integrityJobs.Close)
	w.integrity = application.NewWorkerIntegrity(store, storage.WorkerIntegrityFiles{}, w.integrityJobs, bus, policy, func(folder string) string { return filepath.Join(cfg.MediaLocation, folder) }, clock)
	return w, nil
}

// Close 在角色已停止四个业务组和所有watch/cron后逆序释放自有资源；借用pool/bus/policy保持有效。
// 关闭幂等且收集全部错误，不删除、迁移或清空任何媒体、备份和任务。
func (w *managementWorker) Close() error {
	w.closeOnce.Do(func() {
		for i := len(w.releases) - 1; i >= 0; i-- {
			w.closeErr = errors.Join(w.closeErr, w.releases[i]())
		}
	})
	return w.closeErr
}
