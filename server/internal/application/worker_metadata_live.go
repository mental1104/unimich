package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"sync"
)

// WorkerMetadataLive 链接原CID匹配资产；不改变原三项并发独立提交和后续隐藏事件。
type WorkerMetadataLive struct {
	store  ports.WorkerMetadataMotionStore
	events ports.WorkerMetadataHideEvents
}

// NewWorkerMetadataLive 借用store/events，不读取或更改任何图库资产。
func NewWorkerMetadataLive(store ports.WorkerMetadataMotionStore, events ports.WorkerMetadataHideEvents) *WorkerMetadataLive {
	return &WorkerMetadataLive{store, events}
}

// LinkWorkerMetadataLive 在ctx下按原owner/library/CID查反类型，三项独立更新后才通知motion所属用户。
func (s *WorkerMetadataLive) LinkWorkerMetadataLive(ctx context.Context, asset ports.WorkerMetadataAsset, cid string) error {
	if cid == "" {
		return nil
	}
	match, e := s.store.FindWorkerMetadataLive(ctx, asset, cid)
	if e != nil {
		return e
	}
	if match == nil {
		return nil
	}
	photoID, motionID, owner := asset.ID, match.ID, match.OwnerID
	if asset.Type != "IMAGE" {
		photoID, motionID, owner = match.ID, asset.ID, asset.OwnerID
	}
	actions := []func() error{func() error { return s.store.LinkWorkerMetadataMotion(ctx, photoID, motionID) }, func() error { return s.store.HideWorkerMetadataMotion(ctx, motionID) }, func() error { return s.store.RemoveWorkerMetadataMotionAlbums(ctx, motionID) }}
	var pending sync.WaitGroup
	pending.Add(len(actions))
	var first error
	var mu sync.Mutex
	for _, action := range actions {
		go func() {
			defer pending.Done()
			if e := action(); e != nil {
				mu.Lock()
				if first == nil {
					first = e
				}
				mu.Unlock()
			}
		}()
	}
	pending.Wait()
	if first != nil {
		return first
	}
	if s.events == nil {
		return errors.New("worker metadata hidden event not wired")
	}
	return s.events.AssetHidden(ctx, owner, motionID)
}
