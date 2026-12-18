package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type hlsLeaseStore interface {
	StartHLS(context.Context, string, string) (domain.HLSStream, string, int, *int, error)
	RenewHLS(context.Context, string, string) error
	DeleteWorkerHLSSession(context.Context, string) error
}
type hlsDirectories interface {
	HLSDirectory(string, string, int) (string, error)
	RemoveWorkerHLSSessionDirectory(context.Context, ports.WorkerExpiredHLSSession) error
}
type hlsReplies interface {
	HLSResult(context.Context, string, domain.HLSEvent) error
}

type WorkerHLS struct {
	ctx      context.Context
	cancel   context.CancelFunc
	store    hlsLeaseStore
	dirs     hlsDirectories
	bus      hlsReplies
	protocol *HLS
	binary   string
	qsv      bool
	slots    chan struct{}
	pressure chan struct{}
	mu       sync.Mutex
	sessions map[string]*streamLease
	wg       sync.WaitGroup
}
type hlsRequest struct {
	queued time.Time
	name   string
	event  domain.HLSEvent
}

type streamLease struct {
	event    domain.HLSEvent
	cancel   context.CancelFunc
	requests chan hlsRequest
}

var hlsIdentity = regexp.MustCompile("^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$")

func NewWorkerHLS(parent context.Context, store hlsLeaseStore, dirs hlsDirectories, bus hlsReplies, binary string, qsv bool) (*WorkerHLS, error) {
	protocol, err := NewHLS(nil, nil, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	return &WorkerHLS{ctx: ctx, cancel: cancel, store: store, dirs: dirs, bus: bus, protocol: protocol, binary: binary, qsv: qsv, slots: make(chan struct{}, 2), pressure: make(chan struct{}, 1), sessions: make(map[string]*streamLease)}, nil
}

func (w *WorkerHLS) Close() error {
	w.mu.Lock()
	w.cancel()
	w.mu.Unlock()
	w.wg.Wait()
	return nil
}

func (w *WorkerHLS) reply(name string, e domain.HLSEvent, message string) {
	if message != "" {
		e.Error = &message
	}
	ctx, cancel := context.WithTimeout(w.ctx, time.Second)
	defer cancel()
	if err := w.bus.HLSResult(ctx, name, e); err != nil && w.ctx.Err() == nil {
		slog.Warn("HLS result publish failed", "event", name)
	}
}

func (w *WorkerHLS) failed(e domain.HLSEvent, msg string) {
	w.reply("HlsInitResult", e, msg)
	w.reply("HlsSegmentResult", e, msg)
}

// Handle 在订阅线程只分派请求。每个会话顺序处理相邻预热和重复请求，结束信号直接取消 FFmpeg。
func (w *WorkerHLS) Handle(name string, e domain.HLSEvent) error {
	if !hlsIdentity.MatchString(e.SessionID) {
		return errors.New("invalid HLS session")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ctx.Err() != nil {
		return w.ctx.Err()
	}
	s := w.sessions[e.SessionID]
	switch name {
	case "HlsSessionRequest":
		if !hlsIdentity.MatchString(e.OwnerID) || !hlsIdentity.MatchString(e.AssetID) {
			return errors.New("invalid HLS owner or asset")
		}
		if s == nil {
			if len(w.sessions) >= 256 {
				w.reply("HlsSessionResult", e, "HLS session limit reached")
				return nil
			}
			ctx, cancel := context.WithCancel(w.ctx)
			s = &streamLease{event: e, cancel: cancel, requests: make(chan hlsRequest, 32)}
			w.sessions[e.SessionID] = s
			w.wg.Add(1)
			go w.run(ctx, s)
			return nil
		}
		if s.event.OwnerID != e.OwnerID || s.event.AssetID != e.AssetID {
			w.reply("HlsSessionResult", e, "HLS session mismatch")
			return nil
		}
		e = s.event
	case "HlsSessionEnd":
		if s != nil {
			s.cancel()
		}
		return nil
	case "HlsHeartbeat":
		// 待处理的每个请求都会续租并重置空闲时间。合并播放心跳，为真实分片留出队列容量。
		if s == nil || len(s.requests) > 0 {
			return nil
		}
	case "HlsSegmentRequest":
		if s == nil || s.event.AssetID != e.AssetID || e.VariantIndex == nil || e.SegmentIndex == nil || *e.VariantIndex < 0 || *e.VariantIndex >= len(w.protocol.constants.Variants) || *e.SegmentIndex < 0 {
			w.failed(e, "Invalid HLS segment request")
			return nil
		}
	default:
		return errors.New("unknown HLS event")
	}
	select {
	case s.requests <- hlsRequest{queued: time.Now(), name: name, event: e}:
	default:
		if name == "HlsSegmentRequest" {
			w.failed(e, "HLS session busy")
		} else if name == "HlsSessionRequest" {
			w.reply("HlsSessionResult", e, "HLS session busy")
		}
	}
	return nil
}

func (w *WorkerHLS) run(ctx context.Context, s *streamLease) {
	start := s.event
	id := start.SessionID
	defer w.wg.Done()
	defer func() { s.cancel(); w.mu.Lock(); delete(w.sessions, id); w.mu.Unlock() }()
	create, stop := context.WithTimeout(ctx, 4*time.Second)
	stream, path, video, audio, err := w.store.StartHLS(create, id, start.AssetID)
	stop()
	if err != nil {
		w.reply("HlsSessionResult", start, "Failed to create HLS session")
		return
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if w.dirs.RemoveWorkerHLSSessionDirectory(cleanup, ports.WorkerExpiredHLSSession{ID: id, OwnerID: start.OwnerID}) != nil || w.store.DeleteWorkerHLSSession(cleanup, id) != nil {
			slog.Warn("HLS cleanup deferred to lease expiry")
		}
		w.reply("HlsSessionEnd", domain.HLSEvent{SessionID: id}, "")
	}()
	// 在回复会话成功前核对挂载上的原片，避免播放器为缺失的源文件逐档重复启动编码器。
	// 失败沿用会话错误与租约清理流程，下一次打开重新读取数据库与挂载状态。
	if !filepath.IsAbs(path) || !hlsNonempty(path) {
		slog.Warn("HLS source unavailable")
		w.reply("HlsSessionResult", start, "HLS source unavailable")
		return
	}
	fps, gop, count, _, err := w.protocol.segmentation(stream)
	if err != nil {
		w.reply("HlsSessionResult", start, "Invalid HLS metadata")
		return
	}
	preview := start.Preview != nil && *start.Preview
	w.reply("HlsSessionResult", start, "")
	idle := time.NewTimer(5 * time.Minute)
	defer idle.Stop()
	renewed := time.Now()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-idle.C:
			return
		case request := <-s.requests:
			e := request.event
			idle.Reset(5 * time.Minute)
			if time.Since(renewed) >= 15*time.Minute {
				renew, cancel := context.WithTimeout(ctx, 3*time.Second)
				err = w.store.RenewHLS(renew, id, start.AssetID)
				cancel()
				if err != nil {
					return
				}
				renewed = time.Now()
			}
			if request.name == "HlsSessionRequest" {
				w.reply("HlsSessionResult", e, "")
				continue
			}
			if request.name == "HlsHeartbeat" {
				continue
			}
			v, i := *e.VariantIndex, *e.SegmentIndex
			dir, err := w.dirs.HLSDirectory(start.OwnerID, id, v)
			if err != nil || i >= count {
				w.failed(e, "Invalid HLS segment")
				continue
			}
			job := hlsEncode{binary: w.binary, dir: dir, path: path, video: video, audio: audio, preview: preview, qsv: w.qsv && !preview, variant: w.protocol.constants.Variants[v], fps: fps, gop: gop, index: i, count: count, stream: stream}
			task, cancel := context.WithTimeout(ctx, 13*time.Second)
			if dirs, ok := w.dirs.(hlsCacheFiles); ok {
				job.allowBatch = func() bool {
					if dirs.AllowHLSBatch(task, job.variant == mobileHEVC[2]) {
						return true
					}
					select {
					case w.pressure <- struct{}{}:
					default:
					}
					return false
				}
			}
			err = job.render(task, w.slots, func(index int) {
				if index == i {
					if i == 0 {
						slog.Info("HLS first segment ready", "variant", v, "preview", preview, "request_ms", time.Since(request.queued).Milliseconds())
					}
					w.reply("HlsInitResult", e, "")
				}
				result := e
				result.SegmentIndex = &index
				w.reply("HlsSegmentResult", result, "")
			})
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Warn("HLS transcode failed", "variant", v, "segment", i, "reason", fmt.Sprintf("%T", err))
				w.failed(e, "HLS transcode failed")
			}
		}
	}
}
