package application

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"hash"
	"strings"
	"sync"
	"time"
)

// ErrMaintenanceActionUnavailable 标记未装配 FUTO 执行器的维护服务；真实 app 必须在 Resume 前绑定依赖。
var ErrMaintenanceActionUnavailable = errors.New("maintenance action execution is not implemented")

// Maintenance 拥有当前服务代的维护密钥/状态；切换先写原数据库，再通知事件并请求上层重建服务。
type Maintenance struct {
	store        ports.MaintenanceStore
	files        ports.InstallDetector
	events       ports.MaintenanceEvents
	restart      func()
	setupAllowed bool
	active       bool
	secret       string
	mu           sync.RWMutex
	status       domain.MaintenanceStatus
	restorer     ports.DatabaseRestorer
	ctx          context.Context
	cancel       context.CancelFunc
	work         sync.WaitGroup
	pending      *domain.MaintenanceAction
	rollbackJobs *FutoJobs
}

// NewMaintenance 随 ctx 读取已持久化状态，files/events/restorer 借用；restart 请求当前 HTTP 服务优雅重建。
// forceNormal 仅用于同一二进制的内部回环健康探针，不能由 HTTP 输入控制；Close 取消并等待后台恢复后再回收连接。
func NewMaintenance(ctx context.Context, store ports.MaintenanceStore, files ports.InstallDetector, events ports.MaintenanceEvents, restart func(), setupAllowed bool, restorer ports.DatabaseRestorer, forceNormal bool) (*Maintenance, error) {
	var state domain.MaintenanceState
	var e error
	if !forceNormal {
		state, e = store.ReadMaintenance(ctx)
	}
	if e != nil {
		return nil, e
	}
	serviceCtx, cancel := context.WithCancel(ctx)
	s := &Maintenance{store: store, files: files, events: events, restart: restart, setupAllowed: setupAllowed, active: state.Active, secret: state.Secret, status: domain.MaintenanceStatus{Active: state.Active, Action: "end"}, restorer: restorer, ctx: serviceCtx, cancel: cancel, pending: state.Action}
	if state.Active {
		if state.Secret == "" {
			cancel()
			return nil, errors.New("maintenance secret is missing")
		}
		s.status.Action = "start"
		if state.Action != nil {
			s.status.Action = state.Action.Action
		}
	}
	return s, nil
}

// Close 在本代 HTTP 停止接收后取消恢复子进程并等待后台作业退出，随后装配层才关闭数据库/文件连接。
func (s *Maintenance) Close() { s.cancel(); s.work.Wait() }

// Resume 在维护 Socket.IO/备份执行器装配后恢复数据库或 FUTO 回滚动作；只由装配入口调用一次。
func (s *Maintenance) Resume() {
	if s.active && s.pending != nil && s.pending.Action == "restore_database" {
		s.startDatabaseRestore(*s.pending)
	}
	if s.active && s.pending != nil && s.pending.Action == "rollback" {
		s.startRollback(*s.pending)
	}
	s.pending = nil
}

// Active 返回本服务代是否为独立维护服务，值在本代生命周期中不变。
func (s *Maintenance) Active() bool { return s.active }

// ReceiveStatus 接收原维护服务广播的 status 副本，只更新本代内存，不改数据库状态或接受客户端直传。
func (s *Maintenance) ReceiveStatus(status domain.MaintenanceStatus) {
	s.mu.Lock()
	s.status = status
	s.mu.Unlock()
}

// Status 返回 token 可见的状态副本；匿名/无效凭据只隐藏实际错误，不隐藏 action 和进度。
func (s *Maintenance) Status(token string) domain.MaintenanceStatus {
	s.mu.RLock()
	status := s.status
	s.mu.RUnlock()
	if status.Error != "" {
		if _, e := s.Login(token); e != nil {
			status.Error = "Something went wrong, see logs!"
		}
	}
	return status
}

// DetectInstall 随 ctx 执行原文件系统探测，不允许使用客户端指定的存储路径。
func (s *Maintenance) DetectInstall(ctx context.Context) ([]domain.InstallFolder, error) {
	return s.files.DetectInstall(ctx)
}

// Login 验证维护 token 而非普通会话；保留 JOSE 完整载荷和可选 NumericDate，无凭据及签名/时效失败文案不同。
func (s *Maintenance) Login(token string) (json.RawMessage, error) {
	if token == "" {
		return nil, fault(domain.Unauthenticated, "Missing JWT Token")
	}
	invalid := fault(domain.Unauthenticated, "Invalid JWT Token")
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, invalid
	}
	header, e := base64.RawURLEncoding.Strict().DecodeString(parts[0])
	if e != nil {
		return nil, invalid
	}
	var protected struct {
		Alg  string   `json:"alg"`
		Crit []string `json:"crit"`
		B64  *bool    `json:"b64"`
	}
	if json.Unmarshal(header, &protected) != nil || protected.B64 != nil && !*protected.B64 {
		return nil, invalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(header, &fields) != nil || fields == nil {
		return nil, invalid
	}
	if _, exists := fields["crit"]; exists {
		if len(protected.Crit) == 0 {
			return nil, invalid
		}
		// JOSE 已知的 b64 扩展只能在头中显式为 true，其他关键扩展全部拒绝。
		for _, extension := range protected.Crit {
			if extension != "b64" || protected.B64 == nil || !*protected.B64 {
				return nil, invalid
			}
		}
	}
	var constructor func() hash.Hash
	switch protected.Alg {
	case "HS256":
		constructor = sha256.New
	case "HS384":
		constructor = sha512.New384
	case "HS512":
		constructor = sha512.New
	default:
		return nil, invalid
	}
	signature, e := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if e != nil {
		return nil, invalid
	}
	mac := hmac.New(constructor, []byte(s.secret))
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return nil, invalid
	}
	payload, e := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if e != nil {
		return nil, invalid
	}
	var claims map[string]json.RawMessage
	if json.Unmarshal(payload, &claims) != nil || claims == nil {
		return nil, invalid
	}
	now := float64(time.Now().Unix())
	for _, key := range []string{"exp", "nbf", "iat"} {
		if raw, ok := claims[key]; ok {
			var value float64
			if len(raw) == 0 || raw[0] == 'n' || json.Unmarshal(raw, &value) != nil {
				return nil, invalid
			}
			if key == "exp" && value <= now || key == "nbf" && value > now {
				return nil, invalid
			}
		}
	}
	return payload, nil
}

// signMaintenanceToken 用原 HS256、iat 和四小时 exp 对 username 签名；secret 为随机十六进制的 UTF-8 字节。
func signMaintenanceToken(secret, username string) (string, error) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256"}`))
	now := time.Now().Unix()
	raw, e := json.Marshal(map[string]any{"username": username, "iat": now, "exp": now + 14400})
	if e != nil {
		return "", e
	}
	unsigned := header + "." + base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(unsigned))
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Start 在正常服务中为 action/username 写入真实维护记录并生成 JWT；end 保持原无操作行为。
// 数据库恢复与 FUTO 回滚在新建维护服务代中按持久化动作执行，不由正常 API 代运行恢复。
func (s *Maintenance) Start(ctx context.Context, action domain.MaintenanceAction, username string) (string, error) {
	if action.Action == "end" {
		return "", nil
	}
	raw := make([]byte, 64)
	if _, e := rand.Read(raw); e != nil {
		return "", e
	}
	secret := hex.EncodeToString(raw)
	token, e := signMaintenanceToken(secret, username)
	if e != nil {
		return "", e
	}
	if e = s.store.SaveMaintenance(ctx, domain.MaintenanceState{Active: true, Secret: secret, Action: &action}); e != nil {
		return "", e
	}
	if e = s.events.MaintenanceRestart(ctx, true); e != nil {
		return "", e
	}
	s.restart()
	return token, nil
}

// StartRestore 随 ctx 先检查原 setup 门禁；只在空实例进入 select_database_restore，不以已有管理员身份绕过该限制。
func (s *Maintenance) StartRestore(ctx context.Context) (string, error) {
	hasAdmin, e := s.store.HasAdmin(ctx)
	if e != nil {
		return "", e
	}
	if hasAdmin || !s.setupAllowed {
		return "", fault(domain.Invalid, "Admin setup is not available")
	}
	return s.Start(ctx, domain.MaintenanceAction{Action: "select_database_restore"}, "admin")
}

// SetAction 更新当前维护状态或结束维护；结束先持久化 false、广播原 AppRestart，再请求重建正常服务。
func (s *Maintenance) SetAction(ctx context.Context, action domain.MaintenanceAction) error {
	if action.Action == "rollback" && s.rollbackJobs == nil {
		return ErrMaintenanceActionUnavailable
	}
	status := domain.MaintenanceStatus{Active: true, Action: action.Action}
	s.mu.Lock()
	s.status = status
	s.mu.Unlock()
	if e := s.events.MaintenanceStatus(ctx, status); e != nil {
		return e
	}
	if action.Action == "restore_database" {
		s.startDatabaseRestore(action)
		return nil
	}
	if action.Action == "rollback" {
		s.startRollback(action)
		return nil
	}
	if action.Action != "end" {
		return nil
	}
	if e := s.store.SaveMaintenance(ctx, domain.MaintenanceState{Active: false}); e != nil {
		return e
	}
	if e := s.events.MaintenanceRestart(ctx, false); e != nil {
		return e
	}
	s.restart()
	return nil
}
