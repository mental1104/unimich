package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/machinelearning"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
)

// workerVectorDependencies 借用完整角色的实际索引状态，避免业务侧新建与配置锁脱节的维数/探针缓存。
// WaitCLIPDimension只等待本进程正在执行的512锁业务；ResetCLIPProbes在实际维数提交后同步重置。
type workerVectorDependencies struct {
	Extension              string
	CLIPProbes, FaceProbes func() int
	WaitCLIPDimension      func(context.Context) error
	ResetCLIPProbes        func()
}

// processingWorker 组合五个推理/判重队列的实际业务，共享唯一模型客户端和配置快照。
// 不启动消费者；Models由完整配置生命周期初始化，people/pool/policy/metrics由角色借用。
type processingWorker struct {
	Models      *machinelearning.TextEncoder
	smart       *application.WorkerSmartSearch
	detection   *application.WorkerFaceDetection
	recognition *application.WorkerFacialRecognition
	duplicates  *duplicateWorker
	ocr         *ocrWorker
	releases    []func() error
	closeOnce   sync.Once
	closeErr    error
}

// newProcessingWorker 按cfg/pool/policy的同一环境组合全部五队列，不在构造时做模型请求或重置向量。
// ctx覆盖角色寿命，indices必须指向实际配置索引服务，clock使用真实角色时钟。
// 构造失败逆序回收自有模型/生产者；成功返回后先停止并排空全部业务，再Close。
func newProcessingWorker(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, policy *application.ServerInfo, people *storage.WorkerPersonFiles, metrics ports.WorkerJobEvents, indices workerVectorDependencies, clock func() time.Time) (result *processingWorker, err error) {
	if pool == nil || policy == nil || people == nil || metrics == nil || clock == nil || indices.CLIPProbes == nil || indices.FaceProbes == nil || indices.WaitCLIPDimension == nil || indices.ResetCLIPProbes == nil {
		return nil, errors.New("processing worker requires shared configuration, model index state and storage")
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	w := &processingWorker{}
	defer func() {
		if err != nil {
			err = errors.Join(err, w.Close())
		}
	}()
	w.Models = machinelearning.NewTextEncoder(ctx, nil)
	w.releases = append(w.releases, func() error { w.Models.Close(); return nil })
	store := postgres.NewIdentityStore(pool)
	clipStore, err := postgres.NewWorkerSmartSearchStore(pool, indices.Extension, indices.WaitCLIPDimension, indices.ResetCLIPProbes)
	if err != nil {
		return nil, err
	}
	clipJobs, err := jobqueue.NewWorkerSmartSearchProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, clipJobs.Close)
	w.smart = application.NewWorkerSmartSearch(clipStore, policy, clipJobs, w.Models, clock)
	faceJobs, err := jobqueue.NewWorkerFaceDetectionProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, faceJobs.Close)
	w.detection = application.NewWorkerFaceDetection(store, policy, faceJobs, w.Models, application.NewPersonCleanup(store, people), clock, workerDuplicateUUID)
	recognitionStore, err := postgres.NewWorkerFacialRecognitionStore(pool, indices.Extension, indices.FaceProbes)
	if err != nil {
		return nil, err
	}
	recognitionJobs, err := jobqueue.NewWorkerFacialRecognitionProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, recognitionJobs.Close)
	w.recognition = application.NewWorkerFacialRecognition(recognitionStore, policy, recognitionJobs, application.NewPersonCleanup(recognitionStore, people), clock)
	w.duplicates, err = newDuplicateWorker(cfg, pool, policy, metrics, indices.CLIPProbes, clock)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.duplicates.Close)
	w.ocr, err = newOCRWorker(cfg, pool, policy, w.Models, metrics, clock)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.ocr.Close)
	return w, nil
}

// Close 在完整角色已排空这五个队列后逆序释放自有资源，最后停止共享模型健康检查；不关闭借用的pool/people。
// 可重复调用，任何关闭错误仍继续回收其余资源，不暂停、清空或删除持久任务。
func (w *processingWorker) Close() error {
	w.closeOnce.Do(func() {
		for i := len(w.releases) - 1; i >= 0; i-- {
			w.closeErr = errors.Join(w.closeErr, w.releases[i]())
		}
	})
	return w.closeErr
}
