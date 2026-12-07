package futobackend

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
	"syscall"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// resticProxy 是本代拥有的原生工具进程；唯一 Wait goroutine 关闭 done，池负责关闭控制连接。
type resticProxy struct {
	command *exec.Cmd
	control *os.File
	done    chan struct{}
	address string
}

// resticProxyPool 按提供方 API 根复用原生代理，不复用账号凭据；配置写入和进程管理由 mu 串行化。
type resticProxyPool struct {
	mu        sync.Mutex
	ctx       context.Context
	binary    string
	bandwidth domain.FutoBandwidth
	processes map[string]*resticProxy
	closed    bool
}

// newResticProxyPool 注入 API 生命周期及工具路径；工具缺失保持原 direct URL 回退，不启动替代服务。
func newResticProxyPool(ctx context.Context, binary string) *resticProxyPool {
	return &resticProxyPool{ctx: ctx, binary: binary, processes: map[string]*resticProxy{}}
}

// proxyQuietHours 保留原控制协议：未设置静默时段也必须传空字符串。
func proxyQuietHours(value domain.FutoBandwidth) string {
	if value.QuietHours == nil {
		return ""
	}
	return *value.QuietHours
}

// stopResticProxy 先 TERM 并回收本池的子进程；一秒后仅对仍未退出的同一进程 KILL，不操作其他 PID。
func stopResticProxy(proxy *resticProxy) {
	_ = proxy.control.Close()
	select {
	case <-proxy.done:
		return
	default:
	}
	_ = proxy.command.Process.Signal(syscall.SIGTERM)
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-proxy.done:
	case <-timer.C:
		_ = proxy.command.Process.Kill()
		<-proxy.done
	}
}

// endpoint 在 ctx 下等待原 FD3 ready 帧，最多十秒；启动失败或进程已退出时允许调用方获取 direct URL。
// id/token 只拼入 Restic 内存 URL，不放入 argv、代理环境或诊断；原协议未额外 URI 编码这两个值。
func (p *resticProxyPool) endpoint(ctx context.Context, apiURL, id, token string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return "", errors.New("backup proxy pool closed")
	}
	proxy := p.processes[apiURL]
	if proxy != nil {
		select {
		case <-proxy.done:
			_ = proxy.control.Close()
			delete(p.processes, apiURL)
			proxy = nil
		default:
		}
	}
	if proxy == nil {
		var err error
		proxy, err = p.start(ctx, apiURL)
		if err != nil {
			return "", err
		}
		p.processes[apiURL] = proxy
	}
	return "rest:http://" + id + ":" + token + "@" + proxy.address, nil
}

// start 在已持池锁时创建双向 FD3（普通 pipe 不支持后续 throttle 写入），成功后 Wait 由单独 goroutine 拥有。
// ctx 只限制 ready 等待，不绑定共享代理寿命；后续请求可继续复用它，整个 API 退出时由 close 回收。
func (p *resticProxyPool) start(ctx context.Context, apiURL string) (*resticProxy, error) {
	binary, err := exec.LookPath(p.binary)
	if err != nil {
		return nil, errors.New("backup proxy executable unavailable")
	}
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("backup proxy control setup failed")
	}
	control, child := os.NewFile(uintptr(fds[0]), "backup-proxy-control"), os.NewFile(uintptr(fds[1]), "backup-proxy-child")
	defer child.Close()
	command := exec.Command(binary)
	command.Env = append(os.Environ(), "RESTIC_PROXY_API_URL="+apiURL, "RESTIC_PROXY_PORT=0", "RESTIC_PROXY_READY_FD=3", "RESTIC_PROXY_THROTTLE_BYTES_PER_SEC="+strconv.FormatFloat(p.bandwidth.BytesPerSec, 'f', -1, 64), "RESTIC_PROXY_THROTTLE_QUIET_HOURS="+proxyQuietHours(p.bandwidth))
	command.ExtraFiles = []*os.File{child}
	// 进程 stderr 可能含提供方细节；不将凭据或内部 URL 转发到 API 日志。
	command.Stdout, command.Stderr = io.Discard, io.Discard
	if err := command.Start(); err != nil {
		_ = control.Close()
		return nil, errors.New("backup proxy start failed")
	}
	proxy := &resticProxy{command: command, control: control, done: make(chan struct{})}
	go func() { _ = command.Wait(); close(proxy.done) }()
	type readiness struct {
		address string
		err     error
	}
	ready := make(chan readiness, 1)
	go func() {
		// 原工具一行 JSON；限制异常工具输出，避免无限增长，关闭 control 会结束挂起读取。
		line, err := bufio.NewReader(io.LimitReader(control, 65536)).ReadBytes('\n')
		var message struct {
			Address string `json:"address"`
		}
		if err == nil {
			err = json.Unmarshal(line, &message)
		}
		ready <- readiness{message.Address, err}
	}()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case value := <-ready:
		if value.err == nil && value.address != "" {
			proxy.address = value.address
			return proxy, nil
		}
	case <-proxy.done:
	case <-ctx.Done():
	case <-p.ctx.Done():
	case <-timer.C:
	}
	stopResticProxy(proxy)
	return nil, errors.New("backup proxy did not report an address")
}

// setBandwidth 更新后续启动环境，并向存活代理发送原 JSON 控制帧；坏连接回收后由下一次请求重建。
func (p *resticProxyPool) setBandwidth(value domain.FutoBandwidth) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bandwidth = value
	message, _ := json.Marshal(map[string]any{"type": "throttle", "throttle": map[string]any{"bytesPerSec": value.BytesPerSec, "quietHours": proxyQuietHours(value)}})
	message = append(message, '\n')
	for key, proxy := range p.processes {
		_ = proxy.control.SetWriteDeadline(time.Now().Add(time.Second))
		if _, err := proxy.control.Write(message); err != nil {
			stopResticProxy(proxy)
			delete(p.processes, key)
		}
	}
}

// close 禁止新进程并等待本池全部子进程退出；重复调用安全，不持有任何远端仓库或用户凭据。
func (p *resticProxyPool) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for key, proxy := range p.processes {
		stopResticProxy(proxy)
		delete(p.processes, key)
	}
}
