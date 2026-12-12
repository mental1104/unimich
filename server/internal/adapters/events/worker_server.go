package events

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/redis/go-redis/v9"
)

// WorkerServerEvent 是原serverSideEmit中worker需要的配置或库变更；不包含客户端消息或连接凭据。
type WorkerServerEvent struct {
	HLS                  domain.HLSEvent
	Name                 string
	OldConfig, NewConfig map[string]any
}

// WorkerServerSubscription 拥有一个角色的阻塞订阅，不拥有ConfigBus或它的Redis客户端。
// 回调按消息顺序串行执行；关闭取消回调context并等待真正退出，不使用后台空轮询。
type WorkerServerSubscription struct {
	sub      *redis.PubSub
	cancel   context.CancelFunc
	done     chan struct{}
	once     sync.Once
	closeErr error
}

// SubscribeWorkerServer 订阅原socket.io-request#/#通道并等待订阅确认；转交配置、图库和实时转码事件。
// parent覆盖完整角色寿命；apply必须处理取消，不能在回调内部同步Close本订阅。
// 无效消息和其它节点事件不执行；自身发布的消息沿原adapter规则跳过，配置/回调错误不输出原payload。
func (b *ConfigBus) SubscribeWorkerServer(parent context.Context, apply func(context.Context, WorkerServerEvent) error) (*WorkerServerSubscription, error) {
	if apply == nil {
		return nil, errors.New("worker server event callback required")
	}
	ctx, cancel := context.WithCancel(parent)
	sub := b.client.Subscribe(ctx, "socket.io-request#/#")
	if _, err := sub.Receive(ctx); err != nil {
		cancel()
		_ = sub.Close()
		return nil, err
	}
	s := &WorkerServerSubscription{sub: sub, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		for ctx.Err() == nil {
			message, err := sub.ReceiveMessage(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				slog.Warn("Worker server event subscription interrupted")
				// 只在断线时有界等待，健康连接一直阻塞读取，避免认证/网络故障造成后台空转。
				timer := time.NewTimer(time.Second)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
				continue
			}
			var packet struct {
				UID  string            `json:"uid"`
				Type int               `json:"type"`
				Data []json.RawMessage `json:"data"`
			}
			if json.Unmarshal([]byte(message.Payload), &packet) != nil || packet.Type != 6 || packet.UID == b.uid || len(packet.Data) == 0 {
				continue
			}
			var event WorkerServerEvent
			if json.Unmarshal(packet.Data[0], &event.Name) != nil {
				continue
			}
			switch event.Name {
			case "HlsSessionRequest", "HlsSessionEnd", "HlsHeartbeat", "HlsSegmentRequest":
				if len(packet.Data) != 2 || json.Unmarshal(packet.Data[1], &event.HLS) != nil {
					continue
				}
			case "ConfigUpdate":
				if len(packet.Data) < 2 {
					continue
				}
				var payload struct {
					Old map[string]any `json:"oldConfig"`
					New map[string]any `json:"newConfig"`
				}
				if json.Unmarshal(packet.Data[1], &payload) != nil || payload.New == nil {
					continue
				}
				event.OldConfig, event.NewConfig = payload.Old, payload.New
			case "LibraryCreate", "LibraryUpdate", "LibraryDelete":
			default:
				continue
			}
			if err = apply(ctx, event); err != nil && ctx.Err() == nil {
				slog.Error("Worker server event failed", "event", event.Name, "error", err)
			}
		}
	}()
	return s, nil
}

// Close 停止接收并等待当前回调退出，可重复调用；不关闭借用的ConfigBus或删除Redis消息/任务。
func (s *WorkerServerSubscription) Close() error {
	s.once.Do(func() { s.cancel(); s.closeErr = s.sub.Close(); <-s.done })
	return s.closeErr
}

// HLSResult 通过原 Socket.IO serverSideEmit 通道回执，不向客户端直接广播。
func (b *ConfigBus) HLSResult(ctx context.Context, name string, event domain.HLSEvent) error {
	packet, err := json.Marshal(map[string]any{"uid": b.uid, "type": 6, "data": []any{name, event}})
	if err != nil {
		return err
	}
	return b.client.Publish(ctx, "socket.io-request#/#", packet).Err()
}
