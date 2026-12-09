package app

import (
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// sidecarWorker 装配三个真实主体和元数据后续派发；借用 pool/metrics，仅拥有两个队列生产者。
// 构造不启动消费者或轮询；调用者先停止并等待任务退出，再 Close。
type sidecarWorker struct {
	tasks     *application.WorkerSidecarTasks
	handlers  application.SidecarWorkerHandlers
	follow    *application.WorkerSidecarFollowUp
	sidecar   *jobqueue.Sidecar
	metadata  *jobqueue.Metadata
	closeOnce sync.Once
	closeErr  error
}

// newSidecarWorker 用 cfg 的同一 Redis、pool、metrics、clock 和已安装绝对 exiftool 路径装配。
// 工具缺失直接报错，不能部署后靠 skipped 掩盖；构造失败回收本轮生产者，不关闭借用资源。
// processSlots至多一个，完整角色提供与元数据读取共享的进程配额，独立验证可省略。
func newSidecarWorker(cfg config.Config, pool *pgxpool.Pool, metrics ports.WorkerJobEvents, exiftool string, clock func() time.Time, processSlots ...ports.WorkerExifConcurrency) (result *sidecarWorker, err error) {
	if len(processSlots) > 1 {
		return nil, errors.New("multiple worker ExifTool concurrency controllers")
	}
	var slots ports.WorkerExifConcurrency
	if len(processSlots) == 1 {
		slots = processSlots[0]
	}
	if pool == nil || metrics == nil || clock == nil || !filepath.IsAbs(exiftool) {
		return nil, errors.New("sidecar worker dependencies required")
	}
	if _, err := exec.LookPath(exiftool); err != nil {
		return nil, errors.New("sidecar ExifTool executable is unavailable")
	}
	sidecar, err := jobqueue.NewSidecar(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	metadata, err := jobqueue.NewMetadata(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		_ = sidecar.Close()
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, metadata.Close(), sidecar.Close())
		}
	}()
	store := postgres.NewIdentityStore(pool)
	selection := application.NewWorkerSidecar(store, storage.WorkerSidecarFiles{}, sidecar)
	write := application.NewWorkerSidecarWrite(store, storage.NewWorkerSidecarWriterWithConcurrency(exiftool, slots))
	follow := application.NewWorkerSidecarFollowUp(store, metadata, clock)
	tasks, err := application.NewWorkerSidecarTasks(application.SidecarWorkerHandlers{Selection: selection, Write: write}, follow, metrics, postgres.NewWorkerJobAdmins(pool))
	if err != nil {
		return nil, err
	}
	return &sidecarWorker{tasks: tasks, handlers: application.SidecarWorkerHandlers{Selection: selection, Write: write}, follow: follow, sidecar: sidecar, metadata: metadata}, nil
}

// Close 等任务已退出后回收拥有的生产者；可重复调用，不暂停/清空队列，不关闭 pool/metrics。
func (s *sidecarWorker) Close() error {
	s.closeOnce.Do(func() { s.closeErr = errors.Join(s.metadata.Close(), s.sidecar.Close()) })
	return s.closeErr
}
