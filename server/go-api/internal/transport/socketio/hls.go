package socketio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/observability"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// hlsPending 保存同一 key 的多个请求及首个监听的超时；服务器锁保护所有状态。
type hlsPending struct {
	waiters map[*hlsSubscription]struct{}
	timer   *time.Timer
}

// hlsSubscription 是单个 HTTP 等待者，只能取消自己；错误通道缓冲避免结果接收阻塞 Redis 处理。
type hlsSubscription struct {
	server *Server
	key    string
	result chan error
	once   sync.Once
}

// Wait 返回本订阅结果或 ctx 取消；调用方必须 defer Close 解除监听。
func (w *hlsSubscription) Wait(ctx context.Context) error {
	select {
	case e := <-w.result:
		return e
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close 幂等移除当前等待者，最后一个离开时停止该 key 的 timer，不影响其他请求。
func (w *hlsSubscription) Close() {
	w.once.Do(func() {
		s := w.server
		s.hlsMutex.Lock()
		defer s.hlsMutex.Unlock()
		group := s.hlsPending[w.key]
		if group == nil {
			return
		}
		delete(group.waiters, w)
		if len(group.waiters) == 0 {
			group.timer.Stop()
			delete(s.hlsPending, w.key)
		}
	})
}

// ListenHLS 在广播前为 key 注册 timeout；同键复用首个 timer，不将早已到达的旧回执当成新请求成功。
func (s *Server) ListenHLS(key string, timeout time.Duration) ports.HLSWait {
	w := &hlsSubscription{server: s, key: key, result: make(chan error, 1)}
	s.hlsMutex.Lock()
	defer s.hlsMutex.Unlock()
	if e := s.ctx.Err(); e != nil {
		w.result <- e
		return w
	}
	group := s.hlsPending[key]
	if group == nil {
		group = &hlsPending{waiters: map[*hlsSubscription]struct{}{}}
		// Stop 不能撤销已经开始等待锁的 timer；绑定本代 group，禁止旧 timer 结束同键的新请求。
		group.timer = time.AfterFunc(timeout, func() { s.completeHLS(key, errors.New("Request timed out"), group) })
		s.hlsPending[key] = group
	}
	group.waiters[w] = struct{}{}
	return w
}

// completeHLS 完成 key 的全部监听；expected 非 nil 时只允许该代 timer 完成自己，nil 用于原 worker 回执。
func (s *Server) completeHLS(key string, result error, expected *hlsPending) {
	s.hlsMutex.Lock()
	defer s.hlsMutex.Unlock()
	group := s.hlsPending[key]
	if group == nil || expected != nil && group != expected {
		return
	}
	group.timer.Stop()
	delete(s.hlsPending, key)
	for w := range group.waiters {
		w.result <- result
	}
}

// RejectHLS 以 reason 拒绝 prefix 下所有监听，供档位切换、租约结束和关闭路径使用。
func (s *Server) RejectHLS(prefix, reason string) {
	s.hlsMutex.Lock()
	defer s.hlsMutex.Unlock()
	for key, group := range s.hlsPending {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		group.timer.Stop()
		delete(s.hlsPending, key)
		for w := range group.waiters {
			w.result <- errors.New(reason)
		}
	}
}

// SendHLS 在 ctx 仍有效时发送已固定 name/event；原 worker 仍拥有租约、转码进程和缓存文件的写入。
func (s *Server) SendHLS(ctx context.Context, name string, event domain.HLSEvent) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	e := s.server.ServerSideEmit(name, event)
	level := slog.LevelDebug
	if name == "HlsSessionRequest" || e != nil {
		level = slog.LevelInfo
	}
	if e != nil {
		level = slog.LevelError
		observability.RecordError(ctx, e)
	}
	attrs := []slog.Attr{slog.String("event", name), slog.String("session_id", event.SessionID), slog.String("asset_id", event.AssetID)}
	attrs = append(attrs, observability.ErrorAttrs(e)...)
	slog.LogAttrs(ctx, level, "Worker HLS event dispatched", attrs...)
	return e
}

// OnHLSSessionEnd 在监听 HTTP 前绑定 fn，回执结束时同步清除 API 轻量状态；不在运行期动态替换。
func (s *Server) OnHLSSessionEnd(fn func(string)) {
	s.hlsMutex.Lock()
	s.hlsEnd = fn
	s.hlsMutex.Unlock()
}

// setupHLS 安装原服务端回执处理器，JSON 解码只接受已知字段，不记录原事件内容。
func (s *Server) setupHLS() {
	for _, eventName := range []string{"HlsSessionResult", "HlsSessionEnd", "HlsSegmentResult", "HlsInitResult"} {
		name := eventName
		s.server.On(name, func(args ...any) {
			if len(args) == 0 {
				return
			}
			raw, e := json.Marshal(args[0])
			if e != nil {
				return
			}
			var event domain.HLSEvent
			if json.Unmarshal(raw, &event) != nil || event.SessionID == "" {
				return
			}
			var failure error
			if event.Error != nil {
				failure = errors.New(*event.Error)
			}
			switch name {
			case "HlsSessionResult":
				s.completeHLS("session:"+event.SessionID, failure, nil)
				if failure != nil {
					s.RejectHLS(event.SessionID+":", failure.Error())
					s.notifyHLSEnd(event.SessionID)
				}
			case "HlsSessionEnd":
				s.RejectHLS(event.SessionID+":", "Session ended")
				s.notifyHLSEnd(event.SessionID)
			case "HlsInitResult":
				if event.VariantIndex != nil {
					s.completeHLS(fmt.Sprintf("%s:%d:init", event.SessionID, *event.VariantIndex), failure, nil)
				}
			case "HlsSegmentResult":
				if event.VariantIndex != nil && event.SegmentIndex != nil {
					s.completeHLS(fmt.Sprintf("%s:%d:%d", event.SessionID, *event.VariantIndex, *event.SegmentIndex), failure, nil)
				}
			}
		})
	}
}

// notifyHLSEnd 复制启动期绑定的回调后释放 broker 锁，再清理 id 状态，避免锁跨应用层调用。
func (s *Server) notifyHLSEnd(id string) {
	s.hlsMutex.Lock()
	fn := s.hlsEnd
	s.hlsMutex.Unlock()
	if fn != nil {
		fn(id)
	}
}
