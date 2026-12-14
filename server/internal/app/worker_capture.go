package app

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/metadata"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/adapters/workerthumbnails"
	"github.com/mental1104/immich/server/internal/capture"
	"github.com/mental1104/immich/server/internal/histogram"
	"github.com/mental1104/immich/server/internal/ports"
)

// 缩略图提交后只交接统计，不复制像素或延长临时文件生命周期。
func enqueueHistogram(store *postgres.IdentityStore) func(context.Context, ports.WorkerThumbnailAssetData, *histogram.Result) {
	return func(ctx context.Context, asset ports.WorkerThumbnailAssetData, h *histogram.Result) {
		if h == nil {
			return
		}
		var data bytes.Buffer
		if err := gob.NewEncoder(&data).Encode(h); err != nil {
			return
		}
		child, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if err := store.EnqueueHistogram(child, asset.ID, asset.CaptureRevision, data.Bytes()); err != nil {
			slog.Warn("capture-histogram dispatch deferred to reconciliation")
		}
	}
}

type captureWorker struct {
	store    *postgres.IdentityStore
	files    *storage.MediaFiles
	renderer *workerthumbnails.Renderer
	reader   *metadata.CaptureReader
}

// 每个槽各自串行复用一个按需启动的 ExifTool。开关、并发和领取锁由数据库原子判定。
// 旁路出错只退避自身，角色退出时等待全部子进程和临时文件回收。
func runCapture(ctx context.Context, store *postgres.IdentityStore, files *storage.MediaFiles, renderer *workerthumbnails.Renderer, exif string) error {
	var group sync.WaitGroup
	for _, stage := range []string{postgres.CaptureAnalysis, postgres.CaptureHistogram} {
		for slot := int32(0); slot < 4; slot++ {
			group.Add(1)
			go func() {
				defer group.Done()
				w := captureWorker{store: store, files: files, renderer: renderer}
				version := int32(histogram.CurrentVersion)
				if stage == postgres.CaptureAnalysis {
					version = capture.MaxVersion()
					w.reader = metadata.NewCaptureReader(exif)
					defer w.reader.Close()
				}
				delay := time.Duration(0)
				for waitCapture(ctx, delay) {
					task, err := store.ClaimCapture(ctx, stage, version, slot)
					delay = 3 * time.Second
					if err == nil && task != nil {
						err = w.process(ctx, *task)
						delay = 0
					}
					if err != nil && ctx.Err() == nil {
						if slot == 0 {
							slog.Warn("capture queue unavailable", "stage", stage)
						}
						delay = 15 * time.Second
					}
				}
			}()
		}
	}
	cursor := ""
	for waitCapture(ctx, 10*time.Second) {
		next, err := store.ReconcileCapture(ctx, cursor)
		if err == nil {
			cursor = next
		} else if ctx.Err() == nil {
			slog.Warn("capture reconciliation deferred")
		}
	}
	group.Wait()
	return nil
}

func waitCapture(ctx context.Context, d time.Duration) bool {
	if d == 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (w captureWorker) process(ctx context.Context, t postgres.CaptureTask) error {
	child, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var hist *histogram.Result
	var result *capture.Result
	var version int32
	reason := ""
	source, err := w.store.CaptureSource(child, t)
	switch {
	case err != nil:
		reason = "source_unavailable"
	case t.Attempts > 3:
		reason = "lease_expired"
	case t.Stage == postgres.CaptureAnalysis:
		version = capture.Version(source.Make, source.Model)
		snapshot := t.Snapshot
		if len(snapshot) == 0 {
			snapshot, err = w.original(child, t, source)
		}
		if err != nil {
			reason = "read_original"
		} else {
			value, parseErr := capture.Parse(snapshot)
			if parseErr != nil {
				reason = "invalid_tags"
			} else {
				result = &value
			}
		}
	case len(t.Snapshot) > 0:
		hist = &histogram.Result{}
		if gob.NewDecoder(bytes.NewReader(t.Snapshot)).Decode(hist) != nil {
			reason = "invalid_histogram"
		}
	case source.Preview == "":
		reason = "missing_preview"
	default:
		hist, err = w.renderer.PreviewHistogram(child, source.Preview)
		if err != nil {
			reason = "read_preview"
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	finish, release := context.WithTimeout(ctx, 10*time.Second)
	defer release()
	err = w.store.FinishCapture(finish, t, reason, version, result, hist)
	if err != nil && reason == "" {
		// 如列约束拒绝一张照片，先回滚整个写入，再单独登记失败，避免持续占用租约。
		return w.store.FinishCapture(finish, t, "persist", 0, nil, nil)
	}
	return err
}

func (w captureWorker) original(ctx context.Context, t postgres.CaptureTask, source postgres.CaptureSource) (data []byte, err error) {
	var path string
	var cleanup func() error
	if source.Backup {
		original, recipe, cause := w.store.WorkerMetadataOriginal(ctx, t.AssetID)
		if cause != nil || recipe == nil {
			return nil, errors.New("missing original recipe")
		}
		path, cleanup, err = w.files.RestoreWorkerMetadataOriginal(ctx, original, recipe)
	} else {
		path, cleanup, err = w.files.ResolveWorkerContentOriginal(ctx, source.OriginalPath)
	}
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, cleanup()) }()
	return w.reader.Read(ctx, path)
}
