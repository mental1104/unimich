// Package photocodex 实现独立模型进程的原生stdio协议；不提供HTTP、数据库或任意浏览器RPC转发。
package photocodex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var (
	errDisconnected = errors.New("Codex disconnected or timed out. Check its executable and login.")
	errRejected     = errors.New("Codex rejected the request. Check login, model and CLI version.")
)

// Options 来自服务端专用模型配置；Executable可为受信任PATH名称，Home/CWD必须由上层校验为专用目录。
// RPCTimeout为单次RPC上限，零使用原30秒，其他值必须为1..300000整数毫秒。
type Options struct {
	Executable, Home, CWD string
	RPCTimeout            time.Duration
}

// Client 惰性拥有一个模型子进程，序号跨重连递增；mu保护当前进程，进程内部独立保护请求和订阅。
// Close仅结束本实例的子进程；关闭后允许显式Connect重连，API生命周期停止由调用方另行控制。
type Client struct {
	options    Options
	mu         sync.Mutex
	current    *connection
	owned      map[*connection]struct{}
	terminated bool
	sequence   atomic.Uint64
}

// rpcResult 传递单个已匹配请求的原始JSON或固定诊断；缓冲通道不阻塞协议读取器。
type rpcResult struct {
	value json.RawMessage
	err   error
}

// listener 持有非阻塞的通知与断线回调；回调在读取协程串行执行，不得同步等待本连接RPC。
type listener struct {
	id           uint64
	notification func(Notification)
	disconnected func()
}

// connection 拥有单次子进程、管道与请求集合；closed/pending/listeners由mu保护，writeMu保持完整行原子写入。
type connection struct {
	owner         *Client
	command       *exec.Cmd
	input         io.WriteCloser
	mu            sync.Mutex
	writeMu       sync.Mutex
	closed        bool
	pending       map[uint64]chan rpcResult
	listeners     []listener
	listenerID    uint64
	ready, exited chan struct{}
	readyError    error
}

// New 校验options的等待上限并返回未启动的客户端；非法等待值不创建目录或进程。
func New(options Options) (*Client, error) {
	if options.RPCTimeout == 0 {
		options.RPCTimeout = 30 * time.Second
	}
	if options.RPCTimeout < time.Millisecond || options.RPCTimeout > 300*time.Second || options.RPCTimeout%time.Millisecond != 0 {
		return nil, errors.New("Invalid Codex RPC timeout")
	}
	return &Client{options: options, owned: map[*connection]struct{}{}}, nil
}

// Connect 在ctx下等待共享的initialize/initialized握手；取消等待不取消其他调用者的初始化。
// 子进程只继承原白名单环境；stderr直接丢弃，禁止把认证或模型输入回显写入API日志。
func (c *Client) Connect(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	c.mu.Lock()
	if e := ctx.Err(); e != nil {
		c.mu.Unlock()
		return e
	}
	if c.terminated {
		c.mu.Unlock()
		return context.Canceled
	}
	s := c.current
	if s == nil {
		command := exec.Command(c.options.Executable, "app-server", "--listen", "stdio://")
		command.Dir = c.options.CWD
		command.Env = []string{"CODEX_HOME=" + c.options.Home}
		for _, key := range []string{"PATH", "HOME", "USERPROFILE", "SystemRoot", "TMPDIR", "TEMP", "TMP"} {
			if value := os.Getenv(key); value != "" {
				command.Env = append(command.Env, key+"="+value)
			}
		}
		input, e := command.StdinPipe()
		if e != nil {
			c.mu.Unlock()
			return errDisconnected
		}
		output, e := command.StdoutPipe()
		if e != nil {
			_ = input.Close()
			c.mu.Unlock()
			return errDisconnected
		}
		stderr, e := command.StderrPipe()
		if e != nil {
			_ = input.Close()
			_ = output.Close()
			c.mu.Unlock()
			return errDisconnected
		}
		if e = command.Start(); e != nil {
			_ = input.Close()
			_ = output.Close()
			_ = stderr.Close()
			c.mu.Unlock()
			return errDisconnected
		}
		s = &connection{owner: c, command: command, input: input, pending: map[uint64]chan rpcResult{}, ready: make(chan struct{}), exited: make(chan struct{})}
		c.current = s
		c.owned[s] = struct{}{}
		// 独立耗尽stderr，不保存可能包含认证或私人路径的原始文本。
		go func() { _, _ = io.Copy(io.Discard, stderr) }()
		go s.read(output)
		go s.initialize()
	}
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ready:
		return s.readyError
	}
}

// initialize 完成本connection的握手并公布终态；失败关闭所有请求，下一次Connect可以重新创建进程。
func (s *connection) initialize() {
	_, e := s.request(context.Background(), "initialize", json.RawMessage(`{"clientInfo":{"name":"immich_photo_copilot","version":"0.1.0"},"capabilities":{"experimentalApi":true}}`))
	if e == nil {
		e = s.write(struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}{"initialized", json.RawMessage(`{}`)})
	}
	if e != nil {
		s.stop()
	}
	s.readyError = e
	close(s.ready)
}

// Request 在ctx下发送已由上层选择的官方method与JSON params，返回未经业务Schema解析的协议结果。
// 调用者须先Connect并按固定响应DTO校验；超时/取消会关闭整个当前连接，迟到响应不能建立幽灵任务。
func (c *Client) Request(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	c.mu.Lock()
	s := c.current
	c.mu.Unlock()
	if s == nil {
		return nil, errDisconnected
	}
	return s.request(ctx, method, params)
}

// request 将单次请求加入本连接，响应/超时/取消只结算一次；ctx和客户端上限任一到达即终止本连接。
func (s *connection) request(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	id := s.owner.sequence.Add(1)
	result := make(chan rpcResult, 1)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errDisconnected
	}
	s.pending[id] = result
	s.mu.Unlock()
	timer := time.NewTimer(s.owner.options.RPCTimeout)
	defer timer.Stop()
	e := s.write(struct {
		ID     uint64          `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}{id, method, params})
	if e != nil {
		s.stop()
	}
	select {
	case answer := <-result:
		return answer.value, answer.err
	case <-ctx.Done():
		s.stop()
		return nil, ctx.Err()
	case <-timer.C:
		s.stop()
		return nil, errDisconnected
	}
}

// Subscribe 为当前连接登记通知/断线回调，返回幂等取消函数；回调必须短小且不能同步等待RPC。
// 初始化后断线返回固定错误；不把旧连接订阅带到后续重连，通知采用原注册顺序。
func (c *Client) Subscribe(notification func(Notification), disconnected func()) (func(), error) {
	c.mu.Lock()
	s := c.current
	c.mu.Unlock()
	if s == nil {
		return nil, errDisconnected
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errDisconnected
	}
	s.listenerID++
	id := s.listenerID
	s.listeners = append(s.listeners, listener{id, notification, disconnected})
	s.mu.Unlock()
	return func() {
		// 只移除自己的订阅，不影响同连接其他线程的临时分析。
		s.mu.Lock()
		defer s.mu.Unlock()
		for index, item := range s.listeners {
			if item.id == id {
				s.listeners = append(s.listeners[:index], s.listeners[index+1:]...)
				break
			}
		}
	}, nil
}

// write 将message编码为一行JSON并串行写入本实例stdin；失败交给调用方关闭连接，不输出原始消息。
func (s *connection) write(message any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return errDisconnected
	}
	return json.NewEncoder(s.input).Encode(message)
}

// read 按原readline逐行解析output；无效包立即断开，读取结束后才Wait以免提前关闭尚有数据的stdout。
func (s *connection) read(output io.Reader) {
	defer func() {
		s.stop()
		_ = s.command.Wait()
		// 已断线进程仍由客户端持有到Wait结束，保证Close也能回收超时后的退休连接。
		s.owner.mu.Lock()
		delete(s.owner.owned, s)
		s.owner.mu.Unlock()
		close(s.exited)
	}()
	reader := bufio.NewReader(output)
	for {
		line, e := reader.ReadBytes('\n')
		if len(line) > 0 && !s.receive(line) {
			return
		}
		if e != nil {
			return
		}
	}
}

// receive 校验一条外部JSON-RPC包；仅传输格式无效时返回false，Schema不匹配的通知按原版忽略。
func (s *connection) receive(line []byte) bool {
	var message map[string]json.RawMessage
	if json.Unmarshal(line, &message) != nil || message == nil {
		return false
	}
	method, e := optionalString(message, "method")
	if e != nil {
		return false
	}
	id, hasID := message["id"]
	var numericID uint64
	if hasID {
		var text string
		if len(id) > 0 && id[0] == '"' {
			if json.Unmarshal(id, &text) != nil {
				return false
			}
		} else {
			var number float64
			if len(id) == 0 || string(id) == "null" || json.Unmarshal(id, &number) != nil {
				return false
			}
			if number >= 0 && number < float64(^uint64(0)) {
				numericID = uint64(number)
				if float64(numericID) != number {
					numericID = 0
				}
			}
		}
	}
	if method != nil && *method != "" && hasID {
		// 所有服务器反向请求均拒绝；不提供审批、shell、MCP、文件或交互工具执行入口。
		e = s.write(struct {
			ID    json.RawMessage `json:"id"`
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}{ID: id, Error: struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}{-32601, "Interactive tools are disabled in Photo Copilot"}})
		return e == nil
	}
	if hasID && len(id) > 0 && id[0] != '"' {
		s.mu.Lock()
		pending := s.pending[numericID]
		delete(s.pending, numericID)
		s.mu.Unlock()
		if pending != nil {
			answer := rpcResult{value: message["result"]}
			if truthy(message["error"]) {
				answer.err = errRejected
			}
			pending <- answer
		}
		return true
	}
	notification, ok := decodeNotification(message)
	if !ok {
		return true
	}
	s.mu.Lock()
	callbacks := append([]listener(nil), s.listeners...)
	s.mu.Unlock()
	for _, item := range callbacks {
		if item.notification != nil {
			item.notification(notification)
		}
	}
	return true
}

// truthy 保留原message.error的JavaScript真值规则；error字段本身按原协议可为任意JSON。
func truthy(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "false" {
		return false
	}
	if raw[0] == '"' {
		var value string
		return json.Unmarshal(raw, &value) != nil || value != ""
	}
	if value, e := strconv.ParseFloat(string(raw), 64); e == nil {
		return value != 0
	}
	return true
}

// stop 幂等关闭本连接并拒绝全部pending；回调在释放锁后执行，不能误清除已经重连的新进程。
func (s *connection) stop() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	pending := s.pending
	s.pending = map[uint64]chan rpcResult{}
	callbacks := s.listeners
	s.listeners = nil
	s.mu.Unlock()
	s.owner.mu.Lock()
	if s.owner.current == s {
		s.owner.current = nil
	}
	s.owner.mu.Unlock()
	_ = s.input.Close()
	// 沿用原Node kill()的SIGTERM，给CLI正常退出机会；只在本实例一秒内未退出时强制结束。
	_ = s.command.Process.Signal(syscall.SIGTERM)
	go func() {
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-s.exited:
		case <-timer.C:
			_ = s.command.Process.Kill()
		}
	}()
	for _, waiting := range pending {
		waiting <- rpcResult{err: errDisconnected}
	}
	for _, item := range callbacks {
		if item.disconnected != nil {
			item.disconnected()
		}
	}
}

// Close 结束并等待本实例当前进程，不影响其他客户端或个人Codex会话；不能在通知回调中同步调用。
func (c *Client) Close() {
	c.mu.Lock()
	owned := make([]*connection, 0, len(c.owned))
	for s := range c.owned {
		owned = append(owned, s)
	}
	c.mu.Unlock()
	for _, s := range owned {
		s.stop()
	}
	for _, s := range owned {
		<-s.exited
	}
}
