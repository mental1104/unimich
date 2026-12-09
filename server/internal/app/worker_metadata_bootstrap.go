package app

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/geodata"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
)

// bootstrapWorkerMetadata 在完整角色启动阶段沿原顺序暂停队列、锁内导入公开地理资源、成功后恢复。
// ctx取消传播并等待导入实际退出；失败保留暂停状态，不能在缺少地理数据时开放部分角色。
func bootstrapWorkerMetadata(ctx context.Context, cfg config.Config, pool *pgxpool.Pool) (err error) {
	queues, err := jobqueue.NewWorkerLoadQueues(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, queues.Close()) }()
	if err = queues.PauseMetadataBootstrap(ctx); err != nil {
		return err
	}
	bootstrap, err := application.NewWorkerGeodataBootstrap(postgres.NewWorkerGeodataBootstrapStore(pool), geodata.NewWorkerBootstrapFiles(cfg.BuildData))
	if err != nil {
		return err
	}
	if err = bootstrap.Initialize(ctx); err != nil {
		return errors.Join(errors.New("metadata service init failed"), err)
	}
	return queues.ResumeMetadataBootstrap(ctx)
}
