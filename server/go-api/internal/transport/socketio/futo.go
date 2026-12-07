package socketio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	rds "github.com/redis/go-redis/v9"
	redis "github.com/zishang520/socket.io/adapters/redis/v3"
	"github.com/zishang520/socket.io/adapters/redis/v3/adapter"
	"github.com/zishang520/socket.io/servers/engine/v3"
	"github.com/zishang520/socket.io/servers/socket/v3"
	"github.com/zishang520/socket.io/v3/pkg/types"
)

// NewFuto 为 parent 下的备份路径建立原独立 Redis key，不加入普通用户房间或发送照片版本事件。
// auth 校验原 HTTP 凭据和 all scope；这里只接纳管理员，拒绝后不保留可接收业务事件的房间。
func NewFuto(parent context.Context, addr, username, password string, db int, auth Authenticator) (*Server, error) {
	if auth == nil {
		return nil, errors.New("backup socket authentication required")
	}
	ctx, cancel := context.WithCancel(parent)
	client := rds.NewClient(&rds.Options{Addr: addr, Username: username, Password: password, DB: db, PoolSize: 4})
	wrapper := redis.NewRedisClient(ctx, client)
	wrapper.On("error", func(args ...any) { /* 凭据及 Redis 连接细节不进入运行日志。 */ })
	opts := socket.DefaultServerOptions()
	opts.SetPath("/api/futo-backups/socket.io")
	opts.SetServeClient(false)
	opts.SetTransports(types.NewSet(engine.WebSocket))
	redisOpts := adapter.DefaultRedisAdapterOptions()
	redisOpts.SetKey("socket.io/api/futo-backups/socket.io")
	opts.SetAdapter(&adapter.RedisAdapterBuilder{Redis: wrapper, Opts: redisOpts})
	server := socket.NewServer(nil, opts)
	result := &Server{server: server, redis: client, ctx: ctx, cancel: cancel, hlsPending: map[string]*hlsPending{}}
	server.On("connection", func(args ...any) {
		peer, ok := args[0].(*socket.Socket)
		if !ok {
			return
		}
		check, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		actor, e := auth(check, peer.Request().Request())
		if e != nil || !actor.User.IsAdmin {
			peer.Disconnect(false)
			time.AfterFunc(500*time.Millisecond, func() { peer.Conn().Close(true) })
			return
		}
		peer.Join(socket.Room("futo-administrators"))
	})
	result.handler = server.ServeHandler(opts)
	return result, nil
}

// futoJSONString 对 text 使用 JSON.stringify 的有效 Unicode 字符串规则，不额外转义 HTML 或 U+2028/U+2029。
// 该函数只用于原协议的事件名；不会把字面反斜杠-u 序列误替换成实际行分隔符。
func futoJSONString(text string) string {
	var value strings.Builder
	value.WriteByte('"')
	for _, r := range text {
		switch r {
		case '"', '\\':
			value.WriteByte('\\')
			value.WriteRune(r)
		case '\b':
			value.WriteString(`\b`)
		case '\f':
			value.WriteString(`\f`)
		case '\n':
			value.WriteString(`\n`)
		case '\r':
			value.WriteString(`\r`)
		case '\t':
			value.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&value, `\u%04x`, r)
			} else {
				value.WriteRune(r)
			}
		}
	}
	value.WriteByte('"')
	return value.String()
}

// BackendCreated 将 ctx 下已提交本地 backend 编成原 JSON 事件名且不添加数据参数，只通知已鉴权管理员。
func (s *Server) BackendCreated(ctx context.Context, backend domain.FutoBackend) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	var description string
	if e := json.Unmarshal(backend.Description, &description); e != nil {
		return e
	}
	value := `{"type":"BackendCreate","backend":{"type":` + futoJSONString(backend.Type) + `,"id":` + futoJSONString(backend.ID) + `,"description":` + futoJSONString(description) + `,"isOnline":` + strconv.FormatBool(backend.IsOnline) + `}}`
	return s.server.To(socket.Room("futo-administrators")).Emit(value)
}

// RepositoryEvent 将已提交的公开仓库 JSON 编为原零参数事件名，保留 create/update 不同字段顺序。
// id 为本地仓库 ID；只有 update 包含 repositoryId，事件不含密码或后端内部配置。
func (s *Server) RepositoryEvent(ctx context.Context, kind, id string, public json.RawMessage) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	var value any
	if kind == "RepositoryCreate" {
		value = struct {
			Type       string          `json:"type"`
			Repository json.RawMessage `json:"repository"`
		}{kind, public}
	} else if kind == "RepositoryDelete" {
		value = struct {
			Type string `json:"type"`
			ID   string `json:"repositoryId"`
		}{kind, id}
	} else {
		value = struct {
			Type       string          `json:"type"`
			ID         string          `json:"repositoryId"`
			Repository json.RawMessage `json:"repository"`
		}{kind, id, public}
	}
	raw, e := domain.FutoJSON(value)
	if e != nil {
		return e
	}
	return s.server.To(socket.Room("futo-administrators")).Emit(string(raw))
}

// ScheduleEvent 将 ctx 下原计划事件编码为零参数 JSON 事件名；完整计划和时间差分保持原字段顺序。
func (s *Server) ScheduleEvent(ctx context.Context, kind, id string, schedule json.RawMessage) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	var value any
	if kind == "ScheduleCreate" {
		value = struct {
			Type     string          `json:"type"`
			Schedule json.RawMessage `json:"schedule"`
		}{kind, schedule}
	} else {
		value = struct {
			Type     string          `json:"type"`
			ID       string          `json:"scheduleId"`
			Schedule json.RawMessage `json:"schedule,omitempty"`
		}{kind, id, schedule}
	}
	raw, e := domain.FutoJSON(value)
	if e != nil {
		return e
	}
	return s.server.To(socket.Room("futo-administrators")).Emit(string(raw))
}

// JobQueued 在 ctx 下广播实际持久化的原 JobCreate，不携带内部任务数据、日志路径或 sequence。
func (s *Server) JobQueued(ctx context.Context, job domain.FutoJobStatus) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	raw, e := domain.FutoJSON(struct {
		Type string               `json:"type"`
		Job  domain.FutoJobStatus `json:"job"`
	}{"JobCreate", job})
	if e != nil {
		return e
	}
	return s.server.To(socket.Room("futo-administrators")).Emit(string(raw))
}

// JobUpdated 在 ctx 下广播实际任务状态差分，delta 不得包含内部 data、日志路径或凭据。
func (s *Server) JobUpdated(ctx context.Context, id, repository string, delta json.RawMessage) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	raw, e := domain.FutoJSON(struct {
		Type       string          `json:"type"`
		ID         string          `json:"jobId"`
		Repository string          `json:"repositoryId"`
		Job        json.RawMessage `json:"job"`
	}{"JobUpdate", id, repository, delta})
	if e != nil {
		return e
	}
	return s.server.To(socket.Room("futo-administrators")).Emit(string(raw))
}

// JobProgressed 在 ctx 下广播由真实工具日志产生的当前进度，不构造额外时钟百分比。
func (s *Server) JobProgressed(ctx context.Context, id, repository string, progress domain.FutoJobProgress) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	raw, e := domain.FutoJSON(struct {
		Type       string                 `json:"type"`
		ID         string                 `json:"jobId"`
		Repository string                 `json:"repositoryId"`
		Progress   domain.FutoJobProgress `json:"progress"`
	}{"JobTick", id, repository, progress})
	if e != nil {
		return e
	}
	return s.server.To(socket.Room("futo-administrators")).Emit(string(raw))
}

// JobCancelled 在 ctx 下广播原无数据参数的取消事件名；不修改其他实例的账本状态。
func (s *Server) JobCancelled(ctx context.Context, id string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	raw, e := domain.FutoJSON(struct {
		Type string `json:"type"`
		ID   string `json:"jobId"`
	}{"JobCancel", id})
	if e != nil {
		return e
	}
	return s.server.To(socket.Room("futo-administrators")).Emit(string(raw))
}

// CloudBackendConnected 在 ctx 下发布原 AuthService 手写的 BackendCreate 事件名；不携带 accessToken/userId。
// backend 字段顺序必须为 id/type/description/isOnline，因为原协议把整个 JSON 用作 Socket.IO 事件名。
func (s *Server) CloudBackendConnected(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	return s.server.To(socket.Room("futo-administrators")).Emit(`{"type":"BackendCreate","backend":{"id":"d0368cdd-39ae-40e1-91d6-d81815c65c7e","type":"yucca","description":"FUTO Backups","isOnline":true}}`)
}

// IntegrationUpdated 在 ctx 下发送原零参数 JSON 事件名；字段按原 getIntegrationsConfig 展开顺序保留。
func (s *Server) IntegrationUpdated(ctx context.Context, value domain.FutoIntegrationsConfig) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	raw, e := domain.FutoJSON(struct {
		Type         string                        `json:"type"`
		Integrations domain.FutoIntegrationsConfig `json:"integrations"`
	}{"IntegrationUpdate", value})
	if e != nil {
		return e
	}
	return s.server.To(socket.Room("futo-administrators")).Emit(string(raw))
}
