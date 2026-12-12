package socketio

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	rds "github.com/redis/go-redis/v9"
	redis "github.com/zishang520/socket.io/adapters/redis/v3"
	"github.com/zishang520/socket.io/adapters/redis/v3/adapter"
	"github.com/zishang520/socket.io/servers/engine/v3"
	"github.com/zishang520/socket.io/servers/socket/v3"
	"github.com/zishang520/socket.io/v3/pkg/types"
	"net/http"
	"sync"
	"time"
)

// Authenticator 在 ctx 下验证握手请求；不应保留 r 或把凭据放入共享房间/日志。
type Authenticator func(context.Context, *http.Request) (domain.Actor, error)

// Server 使用原 Socket.IO v4/Engine.IO 协议和 Redis adapter，负责连接、用户/会话房间及通知投递。
// ctx 管理订阅和延迟通知，Close 在 HTTP 停止接收后关闭所有连接；不把 WebSocket 握手当业务验收。
type Server struct {
	mobile     mobileRegistry
	mobileDone chan struct{}
	hlsMutex   sync.Mutex
	hlsPending map[string]*hlsPending
	hlsEnd     func(string)
	global     *rds.PubSub
	globalDone chan struct{}
	server     *socket.Server
	redis      *rds.Client
	handler    http.Handler
	ctx        context.Context
	cancel     context.CancelFunc
	close      sync.Once
}

// New 在 parent 下创建独立 adapter；addr/username/password/db 指向同一原 worker Valkey，auth 仅在实际连接时执行。
// 返回时先建立 Engine.IO 处理器，供装配层在身份用例建好后才监听；不启动第二个 HTTP 服务或 Node。
// release在已认证连接加入用户房间并发送服务器版本后按连接ctx读取现有发布状态；nil表示不接发布读取器。
func New(parent context.Context, addr, username, password string, db int, auth Authenticator, release func(context.Context) (*domain.ReleaseNotification, error)) (*Server, error) {
	ctx, cancel := context.WithCancel(parent)
	client := rds.NewClient(&rds.Options{Addr: addr, Username: username, Password: password, DB: db, PoolSize: 4})
	wrapper := redis.NewRedisClient(ctx, client)
	wrapper.On("error", func(args ...any) { /* Redis 断连由 adapter 重连；禁止把可能带敏感连接信息的参数直接写日志。 */
	})
	opts := socket.DefaultServerOptions()
	opts.SetPath("/api/socket.io")
	opts.SetServeClient(false)
	opts.SetTransports(types.NewSet(engine.WebSocket))
	opts.SetCors(&types.Cors{Origin: true})
	redisOptions := &adapter.RedisAdapterOptions{}
	redisOptions.SetParser(redisDateParser{})
	opts.SetAdapter(&adapter.RedisAdapterBuilder{Redis: wrapper, Opts: redisOptions})
	server := socket.NewServer(nil, opts)
	result := &Server{hlsPending: map[string]*hlsPending{}, server: server, redis: client, ctx: ctx, cancel: cancel}
	if auth == nil {
		cancel()
		_ = client.Close()
		return nil, errors.New("socket authentication is required")
	}
	server.On("connection", func(args ...any) {
		peer, ok := args[0].(*socket.Socket)
		if !ok {
			return
		}
		check, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		actor, e := auth(check, peer.Request().Request())
		if e != nil {
			_ = peer.Emit("error", "unauthorized")
			// 此库强关 transport 会抢先丢掉未刷出的 error；先发送 namespace disconnect，让客户端按原顺序收包。
			peer.Disconnect(false)
			time.AfterFunc(500*time.Millisecond, func() { peer.Conn().Close(true) })
			return
		}
		peer.Join(socket.Room(actor.User.ID))
		if actor.Session != nil {
			peer.Join(socket.Room(actor.Session.ID))
			result.bindMobile(peer, actor, auth)
		}
		_ = server.To(socket.Room(actor.User.ID)).Emit("on_server_version", map[string]any{"major": 3, "minor": 4, "patch": 2, "prerelease": nil, "featureLevel": 2})
		// 原WebsocketConnect先向用户房间发版本，再读取发布配置/元数据；已有同用户连接也收到通知。
		if release != nil {
			notification, err := release(check)
			if err != nil {
				_ = peer.Emit("error", "unauthorized")
				peer.Disconnect(false)
				time.AfterFunc(500*time.Millisecond, func() { peer.Conn().Close(true) })
				return
			}
			if notification != nil {
				_ = server.To(socket.Room(actor.User.ID)).Emit("on_new_release", notification)
			}
		}
	})
	result.setupHLS()
	result.handler = server.ServeHandler(opts)
	if e := result.subscribeGlobal(); e != nil {
		result.cancel()
		_ = result.global.Close()
		result.server.Close(nil)
		_ = client.Close()
		return nil, e
	}
	return result, nil
}

// ServeHTTP 将 w/r 交给真实 Engine.IO；原服务仅启用 websocket，polling 等传输由协议库拒绝。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// Close 幂等终止订阅、延迟通知和所有 websocket；调用者先停止新请求，不单独关闭外部原 worker。
func (s *Server) Close() error {
	s.close.Do(func() {
		s.cancel()
		if s.mobileDone != nil {
			<-s.mobileDone
		}
		s.RejectHLS("", "Server closed")
		if s.global != nil {
			_ = s.global.Close()
		}
		s.server.Close(nil)
		_ = s.redis.Close()
		if s.globalDone != nil {
			<-s.globalDone
		}
	})
	return nil
}

// SessionDeleted 在应用生命周期内等待原 500ms，再仅向 id 会话房间发送，不断开现有连接。
func (s *Server) SessionDeleted(ctx context.Context, id string) {
	if ctx.Err() != nil {
		return
	}
	go func() {
		timer := time.NewTimer(500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
			_ = s.server.To(socket.Room(id)).Emit("on_session_delete", id)
		}
	}()
}

// AlbumChanged 在 ctx 下逐个向 userIDs 房间发送 albumID，复用适配器的本地广播和跨进程传播。
// Redis发布错误由已有adapter错误通道处理；保留原HTTP成功/本地刷新，不将已提交写入变成失败响应。
func (s *Server) AlbumChanged(ctx context.Context, albumID string, userIDs []string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	for _, userID := range userIDs {
		if e := s.server.To(socket.Room(userID)).Emit("on_album_update", albumID); e != nil {
			return e
		}
	}
	return nil
}

// AssetUpdated 向 actor 用户房间发送 ctx 下写完的裸 row；映射省略原更新查询未加载的关联。
func (s *Server) AssetUpdated(ctx context.Context, actor domain.Actor, row domain.AssetDetail) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	return s.server.To(socket.Room(actor.User.ID)).Emit("on_asset_update", assetUpdateDTO(row, actor))
}

// AssetHidden 在 ctx 下只向 userID 房间发送 id，保留原 AssetHide 的单 ID 正文。
func (s *Server) AssetHidden(ctx context.Context, userID, id string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	return s.server.To(socket.Room(userID)).Emit("on_asset_hidden", id)
}

// AssetsTrashed 只向 ctx 下 userID 的房间发送 ids，保持原 AssetTrashAll 通知格式。
func (s *Server) AssetsTrashed(ctx context.Context, userID string, ids []string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	return s.server.To(socket.Room(userID)).Emit("on_asset_trash", ids)
}

// AssetsRestored 在 ctx 下只向 userID 房间发送 ids；与原指定资产恢复的数组正文一致。
func (s *Server) AssetsRestored(ctx context.Context, userID string, ids []string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	return s.server.To(socket.Room(userID)).Emit("on_asset_restore", ids)
}

// StacksChanged 在 ctx 下只向 userID 房间发送原无参数堆叠刷新通知；成员由客户端按权限重新读取。
func (s *Server) StacksChanged(ctx context.Context, userID string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	return s.server.To(socket.Room(userID)).Emit("on_asset_stack_update")
}

// PhotoEditStackChanged 在ctx下只向ownerID房间发送原无参数on_asset_stack_update通知。
func (s *Server) PhotoEditStackChanged(ctx context.Context, ownerID string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	return s.server.To(socket.Room(ownerID)).Emit("on_asset_stack_update")
}
