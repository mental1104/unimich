package socketio

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	rds "github.com/redis/go-redis/v9"
	redis "github.com/zishang520/socket.io/adapters/redis/v3"
	"github.com/zishang520/socket.io/adapters/redis/v3/adapter"
	"github.com/zishang520/socket.io/servers/engine/v3"
	"github.com/zishang520/socket.io/servers/socket/v3"
	"github.com/zishang520/socket.io/v3/pkg/types"
	"net/http"
)

// NewMaintenance 为 parent 生命周期创建原维护 Socket.IO：任何连接可进入 public，合法维护 Cookie 进入 private。
// addr/username/password/db 指向原 Redis；maintenance 提供 JWT/状态，restart 请求服务代重建，返回的 Server 由调用者关闭。
func NewMaintenance(parent context.Context, addr, username, password string, db int, maintenance *application.Maintenance, restart func()) (*Server, error) {
	ctx, cancel := context.WithCancel(parent)
	client := rds.NewClient(&rds.Options{Addr: addr, Username: username, Password: password, DB: db, PoolSize: 4})
	wrapper := redis.NewRedisClient(ctx, client)
	wrapper.On("error", func(args ...any) { /* 禁止把 Redis 错误参数里的连接凭据输出到日志。 */ })
	opts := socket.DefaultServerOptions()
	opts.SetPath("/api/socket.io")
	opts.SetServeClient(false)
	opts.SetTransports(types.NewSet(engine.WebSocket))
	opts.SetCors(&types.Cors{Origin: true})
	opts.SetAdapter(&adapter.RedisAdapterBuilder{Redis: wrapper, Opts: &adapter.RedisAdapterOptions{}})
	server := socket.NewServer(nil, opts)
	result := &Server{server: server, redis: client, ctx: ctx, cancel: cancel, hlsPending: map[string]*hlsPending{}}
	server.On("connection", func(args ...any) {
		peer, ok := args[0].(*socket.Socket)
		if !ok {
			return
		}
		room := "public"
		token := maintenanceSocketToken(peer.Request().Request())
		if _, e := maintenance.Login(token); e == nil {
			room = "private"
		}
		peer.Join(socket.Room(room))
	})
	server.On("MaintenanceStatus", func(args ...any) {
		if len(args) == 0 {
			return
		}
		raw, e := json.Marshal(args[0])
		if e != nil {
			return
		}
		var status domain.MaintenanceStatus
		if json.Unmarshal(raw, &status) == nil {
			maintenance.ReceiveStatus(status)
		}
	})
	result.OnRestart(restart)
	result.handler = server.ServeHandler(opts)
	return result, nil
}

// maintenanceSocketToken 只从 r 的原 Cookie 读取维护 JWT，不复用普通 Socket.IO auth.token。
func maintenanceSocketToken(r *http.Request) string {
	cookie, e := r.Cookie("immich_maintenance_token")
	if e != nil {
		return ""
	}
	return cookie.Value
}

// OnRestart 接收原 Redis adapter 的 AppRestart 服务事件并调用 restart；不允许客户端业务包直接触发。
func (s *Server) OnRestart(restart func()) {
	s.server.On("AppRestart", func(args ...any) { restart() })
}
