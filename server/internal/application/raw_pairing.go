package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// RawPairing 执行原 AssetStackNikonPair 任务；沿用旧线名，不把无变更当作失败。
type RawPairing struct {
	store  ports.RawPairingStore
	events ports.StackEvents
}

// NewRawPairing 借用 store/events；连接与发布器由进程装配层关闭。
func NewRawPairing(store ports.RawPairingStore, events ports.StackEvents) *RawPairing {
	return &RawPairing{store: store, events: events}
}

// Run 在 ctx 下为精确 assetID/ownerID 尝试归组；仅有变更时通知该用户刷新叠放。
// 数据库或发布错误保留给统一任务执行器；没有匹配或重复执行无变化仍返回 success。
func (s *RawPairing) Run(ctx context.Context, assetID, ownerID string) (domain.WorkerJobOutcome, error) {
	id, err := s.store.AutoStackRawPair(ctx, assetID, ownerID)
	if err != nil {
		return "", err
	}
	if id != "" {
		if err := s.events.StacksChanged(ctx, ownerID); err != nil {
			return "", err
		}
	}
	return domain.WorkerJobSuccess, nil
}

// HandleWorkerJob 将原 AssetStackNikonPair 信封转换为明确资产/所有者参数；不接受其他队列任务。
// JSON/数据库/事件错误交给统一执行器；队列所有权及完整性由装配层控制。
func (s *RawPairing) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Name != "AssetStackNikonPair" || job.Queue != "nikonPairing" {
		return "", errors.New("unsupported raw pairing job")
	}
	var payload struct {
		AssetID string `json:"assetId"`
		OwnerID string `json:"ownerId"`
	}
	if err := json.Unmarshal(job.Data, &payload); err != nil {
		return "", err
	}
	return s.Run(ctx, payload.AssetID, payload.OwnerID)
}
