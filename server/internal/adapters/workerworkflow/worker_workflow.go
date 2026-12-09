package workerworkflow

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	extism "github.com/extism/go-sdk"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/tetratelabs/wazero"
)

// WorkerWorkflowRuntime 使用官方纯 Go Extism SDK 运行原 WASM，不通过 Node 代理业务或自制部分 ABI。
type WorkerWorkflowRuntime struct {
	mu     sync.Mutex
	pools  map[string]*workerWorkflowPool
	host   ports.WorkerWorkflowHostServices
	secret []byte
	clock  func() time.Time
	logger func(string)
}

// workerWorkflowPool 对每个原实例键保留 1..5 个可复用实例；并发调用不共享 WASM 内存。
type workerWorkflowPool struct {
	compiled *extism.CompiledPlugin
	mu       sync.Mutex
	idle     []*extism.Plugin
	slots    chan struct{}
	label    string
}

// workerWorkflowContext 将每次方法的 allowedHosts 传给宿主函数，避免不同调用间权限串用。
type workerWorkflowContext struct{}

// NewWorkerWorkflowRuntime 为 host 创建每次启动独立的 JWT 秘密；clock/logger 供生命周期及原日志接线。
func NewWorkerWorkflowRuntime(host ports.WorkerWorkflowHostServices, clock func() time.Time, logger func(string)) (*WorkerWorkflowRuntime, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	if clock == nil {
		clock = time.Now
	}
	if logger == nil {
		logger = func(string) {}
	}
	return &WorkerWorkflowRuntime{pools: map[string]*workerWorkflowPool{}, host: host, secret: secret, clock: clock, logger: logger}, nil
}

// SignWorkerWorkflow 签发原 HS256 userId/iat 负载，不把令牌作为持久化登录会话保存。
func (r *WorkerWorkflowRuntime) SignWorkerWorkflow(user string) (string, error) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	body, err := json.Marshal(map[string]any{"userId": user, "iat": r.clock().Unix()})
	if err != nil {
		return "", err
	}
	value := header + "." + base64.RawURLEncoding.EncodeToString(body)
	mac := hmac.New(sha256.New, r.secret)
	mac.Write([]byte(value))
	return value + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// verify 校验原 HS256 允许算法、签名和 userId，并保留 JWT exp/nbf 限制；失败统一原 Invalid token。
func (r *WorkerWorkflowRuntime) verify(token string) (string, error) {
	invalid := errors.New("Invalid token")
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", invalid
	}
	head, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", invalid
	}
	var h struct {
		Alg string `json:"alg"`
	}
	if json.Unmarshal(head, &h) != nil || h.Alg != "HS256" {
		return "", invalid
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", invalid
	}
	mac := hmac.New(sha256.New, r.secret)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(mac.Sum(nil), signature) {
		return "", invalid
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", invalid
	}
	var value struct {
		User      string   `json:"userId"`
		Expiry    *float64 `json:"exp"`
		NotBefore *float64 `json:"nbf"`
	}
	if json.Unmarshal(body, &value) != nil || value.User == "" {
		return "", invalid
	}
	now := float64(r.clock().Unix())
	if value.Expiry != nil && now >= *value.Expiry || value.NotBefore != nil && now < *value.NotBefore {
		return "", invalid
	}
	return value.User, nil
}

// key 区分原 hostFunctions=false 与 /worker 两个插件实例池。
func key(id string, host bool) string {
	if host {
		return id + "/worker"
	}
	return id
}

// LoadWorkerWorkflowPlugin 编译原数据库字节并预热一个实例；所有宿主导入总被满足，禁用模式调用会 trap。
func (r *WorkerWorkflowRuntime) LoadWorkerWorkflowPlugin(ctx context.Context, p ports.WorkerWorkflowPlugin, host bool) error {
	var funcs []extism.HostFunction
	for _, name := range []string{"searchAlbums", "createAlbum", "addAssetsToAlbum", "addAssetsToAlbums", "httpRequest", "bulkTagAssets"} {
		fn := extism.NewHostFunctionWithStack(name, func(ctx context.Context, current *extism.CurrentPlugin, stack []uint64) {
			if !host {
				panic(errors.New("Calling host functions is not allowed without setting methods[].hostFunctions=true in the plugin manifest"))
			}
			out := r.invokeHost(ctx, current, name, stack[0])
			offset, err := current.WriteBytes(out)
			if err != nil {
				panic(err)
			}
			stack[0] = offset
		}, []extism.ValueType{extism.ValueTypeI64}, []extism.ValueType{extism.ValueTypeI64})
		funcs = append(funcs, fn)
	}
	compiled, err := extism.NewCompiledPlugin(ctx, extism.Manifest{Wasm: []extism.Wasm{extism.WasmData{Data: p.Wasm}}}, extism.PluginConfig{EnableWasi: true, RuntimeConfig: wazero.NewRuntimeConfig().WithCloseOnContextDone(true)}, funcs)
	if err != nil {
		return fmt.Errorf("Unable to instantiate plugin: %s: %w", key(p.ID, host), err)
	}
	instance, err := compiled.Instance(ctx, extism.PluginInstanceConfig{ModuleConfig: wazero.NewModuleConfig().WithStdout(os.Stdout).WithStderr(os.Stderr)})
	if err != nil {
		compiled.Close(ctx)
		return fmt.Errorf("Unable to instantiate plugin: %s: %w", key(p.ID, host), err)
	}
	instance.SetLogger(func(level extism.LogLevel, text string) { r.logger(level.String() + " | " + text) })
	pool := &workerWorkflowPool{compiled: compiled, idle: []*extism.Plugin{instance}, slots: make(chan struct{}, 5), label: p.Name + "@" + p.Version}
	if host {
		pool.label += "/worker"
	}
	for range 5 {
		pool.slots <- struct{}{}
	}
	r.mu.Lock()
	old := r.pools[key(p.ID, host)]
	r.pools[key(p.ID, host)] = pool
	r.mu.Unlock()
	if old != nil {
		old.close(ctx)
	}
	return nil
}

// invokeHost 按原指针 JSON ABI 验证 authToken 并调用真实宿主业务；错误写回原 success/status/message 信封。
func (r *WorkerWorkflowRuntime) invokeHost(ctx context.Context, current *extism.CurrentPlugin, name string, offset uint64) []byte {
	response := map[string]any{}
	input, err := current.ReadBytes(offset)
	if offset == 0 {
		// 冻结原 JS SDK 的 read(0) 返回单零字节 handle；其 JSON.parse 进入普通异常而非缺输入分支。
		response = map[string]any{"success": false, "status": 500, "message": "Internal server error: SyntaxError: Unexpected token '\x00', \"\x00\" is not valid JSON"}
	} else if err != nil {
		response = map[string]any{"success": false, "status": 400, "message": "Called host function without input"}
	} else {
		var value struct {
			Token string          `json:"authToken"`
			Args  json.RawMessage `json:"args"`
		}
		if err = json.Unmarshal(input, &value); err == nil {
			if value.Token == "" {
				err = errors.New("authToken is required")
			} else {
				var owner string
				owner, err = r.verify(value.Token)
				if err == nil {
					hosts, _ := ctx.Value(workerWorkflowContext{}).([]string)
					var raw json.RawMessage
					raw, err = r.host.CallWorkerWorkflowHost(ctx, owner, name, value.Args, hosts)
					if err == nil {
						response = map[string]any{"success": true}
						if len(raw) > 0 {
							response["response"] = raw
						}
					} else {
						var failure *ports.WorkerWorkflowHostError
						if errors.As(err, &failure) {
							response = map[string]any{"success": false, "status": failure.Status, "message": failure.Message}
							err = nil
						}
					}
				}
			}
		}
		if err != nil {
			status := 500
			message := any("Internal server error: Error: " + err.Error())
			if err.Error() == "Invalid token" {
				status = 401
				message = map[string]any{"message": "Invalid token", "error": "Unauthorized", "statusCode": 401}
			}
			response = map[string]any{"success": false, "status": status, "message": message}
		}
	}
	out, _ := json.Marshal(response)
	return out
}

// CallWorkerWorkflowPlugin 借用单个实例运行；ctx 取消会中断池等待和实际 WASM/宿主操作。
func (r *WorkerWorkflowRuntime) CallWorkerWorkflowPlugin(ctx context.Context, id string, host bool, method string, input json.RawMessage, hosts []string) (json.RawMessage, error) {
	r.mu.Lock()
	pool := r.pools[key(id, host)]
	r.mu.Unlock()
	if pool == nil {
		return nil, fmt.Errorf("No loaded plugin found for %s", key(id, host))
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-pool.slots:
	}
	defer func() { pool.slots <- struct{}{} }()
	pool.mu.Lock()
	var instance *extism.Plugin
	if len(pool.idle) > 0 {
		instance = pool.idle[len(pool.idle)-1]
		pool.idle = pool.idle[:len(pool.idle)-1]
	}
	pool.mu.Unlock()
	if instance == nil {
		var err error
		instance, err = pool.compiled.Instance(ctx, extism.PluginInstanceConfig{ModuleConfig: wazero.NewModuleConfig().WithStdout(os.Stdout).WithStderr(os.Stderr)})
		if err != nil {
			return nil, err
		}
		instance.SetLogger(func(level extism.LogLevel, text string) { r.logger(level.String() + " | " + text) })
	}
	defer func() {
		// 被取消的调用可能已由 wazero 关闭实例；不能再放回池影响下一个合法任务。
		if ctx.Err() != nil {
			_ = instance.Close(context.WithoutCancel(ctx))
			return
		}
		pool.mu.Lock()
		pool.idle = append(pool.idle, instance)
		pool.mu.Unlock()
	}()
	_, out, err := instance.CallWithContext(context.WithValue(ctx, workerWorkflowContext{}, append([]string(nil), hosts...)), method, input)
	if err != nil {
		return nil, fmt.Errorf("Plugin method call failed: %s#%s: %w", pool.label, method, err)
	}
	if len(out) > 0 && !json.Valid(out) {
		return nil, fmt.Errorf("Plugin method call failed: %s#%s: invalid JSON", pool.label, method)
	}
	return out, nil
}

// close 仅在生命周期已停止调用后释放实例和编译器，不在运行中的任务中途换插件。
func (p *workerWorkflowPool) close(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, v := range p.idle {
		v.Close(ctx)
	}
	p.compiled.Close(ctx)
}

// Close 在消费者停止后释放本轮插件，不持有数据库或容器生命周期。
func (r *WorkerWorkflowRuntime) Close(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.pools {
		p.close(ctx)
	}
	r.pools = map[string]*workerWorkflowPool{}
}
