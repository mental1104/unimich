package events

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/redis/go-redis/v9"
	"github.com/vmihailenco/msgpack/v5"
	"log/slog"
)

// ConfigBus 发布原 Socket.IO Redis adapter 的服务端和客户端通知，连接由应用装配层关闭。
type ConfigBus struct {
	loggingUpdate func(map[string]any)
	client        *redis.Client
	uid           string
	backupRefresh chan struct{}
	backupCancel  context.CancelFunc
	backupDone    chan struct{}
	searchRefresh chan struct{}
	searchStop    func()
}

// LibraryChanged 在 ctx 下发布原 name 的无参数 serverSideEmit；只接受三个固定事件，不借此代理 TS API。
func (b *ConfigBus) LibraryChanged(ctx context.Context, name string) error {
	if name != "LibraryCreate" && name != "LibraryUpdate" && name != "LibraryDelete" {
		return errors.New("invalid library event")
	}
	defer b.notifyBackupRefresh()
	packet, e := json.Marshal(map[string]any{"uid": b.uid, "type": 6, "data": []string{name}})
	if e != nil {
		return e
	}
	return b.client.Publish(ctx, "socket.io-request#/#", packet).Err()
}

// NewConfigBus 使用 addr/username/password/db 创建原命名空间的发布连接；不在构造时记录或发送凭据。
func NewConfigBus(addr, username, password string, db int) (*ConfigBus, error) {
	var random [12]byte
	if _, e := rand.Read(random[:]); e != nil {
		return nil, e
	}
	return &ConfigBus{client: redis.NewClient(&redis.Options{Addr: addr, Username: username, Password: password, DB: db, PoolSize: 2}), uid: hex.EncodeToString(random[:])}, nil
}

// Close 关闭本发布者拥有的连接；必须在所有配置请求退出后调用。
func (b *ConfigBus) Close() error {
	if b.searchStop != nil {
		b.searchStop()
	}
	if b.backupCancel != nil {
		b.backupCancel()
		<-b.backupDone
	}
	return b.client.Close()
}

// SetBackupRefresh 在开始服务前绑定原 FUTO 目录刷新职责；回调只在独立 parent 生命周期中运行。
// 合并尚未处理的重复通知，关闭时取消并等待，不让 HTTP 断连或 callback 失败改变已保存配置的响应。
func (b *ConfigBus) SetBackupRefresh(parent context.Context, refresh func(context.Context) error) {
	ctx, cancel := context.WithCancel(parent)
	b.backupCancel = cancel
	b.backupRefresh = make(chan struct{}, 1)
	b.backupDone = make(chan struct{})
	go func() {
		defer close(b.backupDone)
		for {
			select {
			case <-ctx.Done():
				return
			case <-b.backupRefresh:
				if e := refresh(ctx); e != nil && ctx.Err() == nil {
					slog.Warn("Backup integration paths refresh failed")
				}
			}
		}
	}()
}

// notifyBackupRefresh 只发送本地唤醒，不把路径、配置或凭据加入日志或额外网络消息。
func (b *ConfigBus) notifyBackupRefresh() {
	if b.backupRefresh == nil {
		return
	}
	select {
	case b.backupRefresh <- struct{}{}:
	default:
	}
}

// ConfigUpdated 将 ctx 下 oldConfig/newConfig 以原 serverSideEmit(type6) 与 on_config_update 广播格式发布。
// 与源一样不等待 worker 业务完成；服务端消息采用 JSON，客户端广播采用 adapter 的 MessagePack 三元组。
func (b *ConfigBus) ConfigUpdated(ctx context.Context, oldConfig, newConfig map[string]any) error {
	if b.loggingUpdate != nil {
		b.loggingUpdate(newConfig)
	}
	defer b.notifySearchRefresh()
	defer b.notifyBackupRefresh()
	clientPacket, e := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{"on_config_update"}}, map[string]any{"rooms": []string{}, "except": []string{}, "flags": map[string]any{}}})
	if e != nil {
		return e
	}
	if e = b.client.Publish(ctx, "socket.io#/#", clientPacket).Err(); e != nil {
		return e
	}
	serverPacket, e := json.Marshal(map[string]any{"uid": b.uid, "type": 6, "data": []any{"ConfigUpdate", map[string]any{"oldConfig": oldConfig, "newConfig": newConfig}}})
	if e != nil {
		return e
	}
	return b.client.Publish(ctx, "socket.io-request#/#", serverPacket).Err()
}

// SetSearchRefresh 在开始服务前绑定原模型配置刷新，合并通知并在退出前等待；调用方须先于编码器调用返回的停止函数。
func (b *ConfigBus) SetSearchRefresh(parent context.Context, refresh func(context.Context) error) func() {
	ctx, cancel := context.WithCancel(parent)
	b.searchRefresh = make(chan struct{}, 1)
	done := make(chan struct{})
	b.searchStop = func() { cancel(); <-done }
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-b.searchRefresh:
				if e := refresh(ctx); e != nil && ctx.Err() == nil {
					slog.Warn("Machine learning configuration refresh failed")
				}
			}
		}
	}()
	return b.searchStop
}

// notifySearchRefresh 只唤醒本进程模型设置，不改变配置保存、原 pubsub 返回值或原 worker 任务。
func (b *ConfigBus) notifySearchRefresh() {
	if b.searchRefresh != nil {
		select {
		case b.searchRefresh <- struct{}{}:
		default:
		}
	}
}

// SetLoggingUpdate 仅在监听前绑定进程日志级别回调；配置保存后执行，不输出配置内容。
func (b *ConfigBus) SetLoggingUpdate(update func(map[string]any)) { b.loggingUpdate = update }
