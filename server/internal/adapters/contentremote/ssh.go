package contentremote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Config 固定受信计算机、专用密钥与主机指纹文件；Executable是已部署的绝对程序路径。
type Config struct {
	Address, User, KeyFile, KnownHosts, Executable string
	// Platform为空时沿用darwin；windows使用原生cmd直接传递二进制标准流。
	Platform string
}

// Validate 检查c的固定端点与凭据可用性；不发起连接，不打印私钥或具体端点。
func (c Config) Validate() error {
	_, _, err := net.SplitHostPort(c.Address)
	if err != nil || c.User == "" {
		return errors.New("Invalid remote inventory configuration")
	}
	if _, err = c.command(); err != nil {
		return err
	}
	_, _, err = c.authentication()
	return err
}

// command 按c.Platform生成固定平台启动命令；路径仅接受安全字符，不允许任意shell片段。
// Windows直接经cmd继承二进制流，避免PowerShell文本管道改写回执。
func (c Config) command() (string, error) {
	switch c.Platform {
	case "", "darwin":
		if regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`).MatchString(c.Executable) {
			return "exec /usr/bin/caffeinate -i " + c.Executable + " --stdio", nil
		}
	case "windows":
		if regexp.MustCompile(`^[A-Za-z]:/[A-Za-z0-9_./-]+\.exe$`).MatchString(c.Executable) {
			return "cmd.exe /d /c " + c.Executable + " --stdio", nil
		}
	}
	return "", errors.New("Invalid remote inventory platform or executable")
}

// authentication 只读取c指定的专用凭据，返回签名器与严格主机校验；失败不暴露凭据内容。
func (c Config) authentication() (ssh.Signer, ssh.HostKeyCallback, error) {
	raw, err := os.ReadFile(c.KeyFile)
	if err != nil {
		return nil, nil, errors.New("Remote inventory key unavailable")
	}
	key, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, nil, errors.New("Invalid remote inventory key")
	}
	check, err := knownhosts.New(c.KnownHosts)
	if err != nil {
		return nil, nil, errors.New("Remote inventory host keys unavailable")
	}
	return key, check, nil
}

// Computer 借用批次ctx持有一个SSH会话；同一实例顺序使用，不允许并发调用。
// 每批关闭会话，原片只经流转发，不授予远端数据库访问。
type Computer struct {
	config  Config
	ctx     context.Context
	conn    net.Conn
	client  *ssh.Client
	session *ssh.Session
	input   io.WriteCloser
	output  io.Reader
	stop    func() bool
}

// NewComputer 借用ctx与已验证cfg创建惰性连接；无需计算的已完成批次不连接计算主机。
func NewComputer(ctx context.Context, cfg Config) *Computer {
	return &Computer{ctx: ctx, config: cfg}
}

// connect 建立有界握手并启动受信程序；任务取消关闭底层连接，防止中断后挂住批次。
func (c *Computer) connect() error {
	key, check, err := c.config.authentication()
	if err != nil {
		return err
	}
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(c.ctx, "tcp", c.config.Address)
	if err != nil {
		return errors.New("Remote inventory unavailable")
	}
	c.conn = conn
	c.stop = context.AfterFunc(c.ctx, func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	// 与OpenSSH一致，优先协商已经登记的主机密钥类型；否则服务端的另一把合法密钥也会被严格校验拒绝。
	// 用不属于服务端的客户端公钥查询已登记候选，仅影响算法选择，真实握手仍必须通过check。
	var algorithms []string
	var mismatch *knownhosts.KeyError
	if errors.As(check(c.config.Address, conn.RemoteAddr(), key.PublicKey()), &mismatch) {
		for _, known := range mismatch.Want {
			if known.Key.Type() == ssh.KeyAlgoRSA {
				algorithms = append(algorithms, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256)
			} else {
				algorithms = append(algorithms, known.Key.Type())
			}
		}
	}
	clientConn, channels, requests, err := ssh.NewClientConn(conn, c.config.Address, &ssh.ClientConfig{User: c.config.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(key)}, HostKeyCallback: check, HostKeyAlgorithms: algorithms})
	if err != nil {
		return fmt.Errorf("Remote inventory authentication failed: %w", err)
	}
	c.client = ssh.NewClient(clientConn, channels, requests)
	c.session, err = c.client.NewSession()
	if err != nil {
		return errors.New("Remote inventory session unavailable")
	}
	c.input, err = c.session.StdinPipe()
	if err != nil {
		return err
	}
	c.output, err = c.session.StdoutPipe()
	if err != nil {
		return err
	}
	c.session.Stderr = io.Discard
	// 程序路径只允许固定安全字符；平台启动器不改变系统级休眠配置。
	command, err := c.config.command()
	if err != nil {
		return err
	}
	if err = c.session.Start(command); err != nil {
		return errors.New("Remote inventory program unavailable")
	}
	return nil
}

// InspectContent 把source的size字节与旧recovery交给远端；ctx取消随批次连接关闭。
// 返回证据、单文件失败码或传输错误；传输错误必须触发批次重试，绝不回落NAS本地计算。
func (c *Computer) InspectContent(ctx context.Context, source io.Reader, size int64, recovery []byte) (domain.ContentEvidence, string, error) {
	var empty domain.ContentEvidence
	if ctx.Err() != nil {
		return empty, "", ctx.Err()
	}
	if c.client == nil {
		if err := c.connect(); err != nil {
			return empty, "", err
		}
	}
	// 每个文件有30分钟硬上限；ctx取消仍会立即关闭连接，不依赖该超时。
	_ = c.conn.SetDeadline(time.Now().Add(30 * time.Minute))
	if err := writeRequest(c.input, source, size, recovery); err != nil {
		return empty, "", errors.New("Remote inventory transfer failed")
	}
	result, err := readResult(c.output)
	if err != nil {
		return empty, "", errors.New("Remote inventory result unavailable")
	}
	return result.Evidence, result.Failure, nil
}

// Close 结束批次会话并取消ctx回调；允许重复调用，不等待失联远端。
func (c *Computer) Close() {
	if c.stop != nil {
		c.stop()
	}
	if c.conn != nil {
		_ = c.conn.Close()
	}
}
