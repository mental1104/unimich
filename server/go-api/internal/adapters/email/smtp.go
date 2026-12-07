package email

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// SMTP 使用 Go 标准库执行 SMTP/MIME；每次 verify/send 新建连接，不复用认证状态或保存凭据。
type SMTP struct{}

// smtpSession 持有连接和取消钩子，所有退出路径关闭连接；不输出服务器或认证内容。
type smtpSession struct {
	client     *smtp.Client
	connection net.Conn
	stop       func() bool
}

// Close 释放会话拥有的连接并停止 ctx 钩子，不覆盖原发送错误。
func (s *smtpSession) Close() { s.stop(); _ = s.connection.Close() }

// smtpAuth 保留原明文 SMTP 也可认证的行为；只有当前请求的内存值被用于 challenge，不写日志。
type smtpAuth struct {
	method, username, password string
	step                       int
}

// Start 根据 server 的能力开始指定认证，PLAIN 发送原三字段编码，LOGIN 等待服务器请求用户名。
func (a *smtpAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if a.method == "PLAIN" {
		return a.method, []byte("\x00" + a.username + "\x00" + a.password), nil
	}
	return "LOGIN", nil, nil
}

// Next 根据 challenge 的 more/步骤返回当前凭据；服务器终态不再发送数据，拒绝未知额外挑战。
func (a *smtpAuth) Next(challenge []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	if a.method != "LOGIN" {
		return nil, errors.New("unexpected SMTP authentication challenge")
	}
	a.step++
	switch a.step {
	case 1:
		return []byte(a.username), nil
	case 2:
		return []byte(a.password), nil
	default:
		return nil, errors.New("excess SMTP authentication challenges")
	}
}

// dialSMTP 在 ctx 下执行原 TCP/TLS/EHLO/STARTTLS/认证阶段，连接超时 5 秒，服务问候最多 30 秒。
func dialSMTP(ctx context.Context, cfg domain.SMTPTransport) (*smtpSession, error) {
	host := cfg.Host
	if host == "" {
		host = "localhost"
	}
	port := cfg.Port
	if port == 0 {
		port = 587
		if cfg.Secure {
			port = 465
		}
	}
	connection, e := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(host, fmt.Sprint(port)))
	if e != nil {
		return nil, e
	}
	rawConnection := connection
	stop := context.AfterFunc(ctx, func() { _ = rawConnection.Close() })
	session := &smtpSession{connection: connection, stop: stop}
	keep := false
	defer func() {
		if !keep {
			session.Close()
		}
	}()
	_ = connection.SetDeadline(time.Now().Add(30 * time.Second))
	tlsConfig := &tls.Config{ServerName: host, InsecureSkipVerify: cfg.IgnoreCert}
	if cfg.Secure {
		secure := tls.Client(connection, tlsConfig)
		if e = secure.HandshakeContext(ctx); e != nil {
			return nil, e
		}
		connection = secure
		session.connection = secure
	}
	client, e := smtp.NewClient(connection, host)
	if e != nil {
		return nil, e
	}
	session.client = client
	_ = connection.SetDeadline(time.Now().Add(10 * time.Minute))
	if e = client.Hello("[127.0.0.1]"); e != nil {
		return nil, e
	}
	if !cfg.Secure {
		if supported, _ := client.Extension("STARTTLS"); supported {
			if e = client.StartTLS(tlsConfig); e != nil {
				return nil, e
			}
		}
	}
	if cfg.Username != "" || cfg.Password != "" {
		supported, methods := client.Extension("AUTH")
		if !supported {
			// 原 forceAuth 未启用：服务器不声明 AUTH 时，即使配置了凭据也跳过认证。
			keep = true
			return session, nil
		}
		available := " " + strings.ToUpper(methods) + " "
		var auth smtp.Auth
		switch {
		case strings.Contains(available, " PLAIN "):
			auth = &smtpAuth{method: "PLAIN", username: cfg.Username, password: cfg.Password}
		case strings.Contains(available, " LOGIN "):
			auth = &smtpAuth{method: "LOGIN", username: cfg.Username, password: cfg.Password}
		case strings.Contains(available, " CRAM-MD5 "):
			auth = smtp.CRAMMD5Auth(cfg.Username, cfg.Password)
		default:
			return nil, errors.New("SMTP authentication method is unsupported")
		}
		if e = client.Auth(auth); e != nil {
			return nil, e
		}
	}
	keep = true
	return session, nil
}

// Verify 在 ctx 下验证 cfg 的 SMTP 可用性，不发送 MAIL/RCPT/DATA。
func (s *SMTP) Verify(ctx context.Context, cfg domain.SMTPTransport) error {
	session, e := dialSMTP(ctx, cfg)
	if e != nil {
		return e
	}
	defer session.Close()
	// 原 verify 在认证完成后即成功，不等待 QUIT 应答。
	_ = session.client.Text.PrintfLine("QUIT")
	return nil
}

// mimePart 向 multipart writer 写入 content 的 QP UTF-8 part；返回实际 I/O 错误，不吞掉关闭失败。
func mimePart(writer *multipart.Writer, content, kind string) error {
	part, e := writer.CreatePart(textproto.MIMEHeader{"Content-Type": {kind + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
	if e != nil {
		return e
	}
	qp := quotedprintable.NewWriter(part)
	if _, e = io.WriteString(qp, content); e != nil {
		return e
	}
	return qp.Close()
}

// messageMIME 解析 message 的地址并生成 Message-ID/MIME；返回原 envelope 地址和完整字节，不使用 shell 或模板执行。
func messageMIME(message domain.OutgoingEmail) (string, string, []byte, []byte, error) {
	from := []*mail.Address{}
	var e error
	if strings.TrimSpace(message.From) != "" {
		from, e = mail.ParseAddressList(message.From)
		if e != nil {
			return "", "", nil, nil, e
		}
	}
	to, e := mail.ParseAddress(message.To)
	if e != nil {
		return "", "", nil, nil, e
	}
	raw := make([]byte, 18)
	if _, e = rand.Read(raw); e != nil {
		return "", "", nil, nil, e
	}
	sender, host := "", "localhost"
	if len(from) > 0 {
		sender = from[0].Address
		if at := strings.LastIndexByte(sender, '@'); at >= 0 {
			host = sender[at+1:]
		}
	}
	id := "<" + base64.RawURLEncoding.EncodeToString(raw) + "@" + host + ">"
	var body bytes.Buffer
	multi := multipart.NewWriter(&body)
	if e = mimePart(multi, message.Content.Text, "text/plain"); e != nil {
		return "", "", nil, nil, e
	}
	if e = mimePart(multi, message.Content.HTML, "text/html"); e != nil {
		return "", "", nil, nil, e
	}
	if e = multi.Close(); e != nil {
		return "", "", nil, nil, e
	}
	var data bytes.Buffer
	if len(from) > 0 {
		values := make([]string, len(from))
		for i, addr := range from {
			values[i] = addr.String()
		}
		fmt.Fprintf(&data, "From: %s\r\n", strings.Join(values, ", "))
	}
	fmt.Fprintf(&data, "To: %s\r\nSubject: %s\r\nMessage-ID: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%q\r\n\r\n", to.String(), mime.QEncoding.Encode("UTF-8", message.Subject), id, time.Now().Format(time.RFC1123Z), multi.Boundary())
	data.Write(body.Bytes())
	return id, sender, []byte(to.Address), data.Bytes(), nil
}

// Send 在 ctx 下用 message 新连接提交真实 MAIL/RCPT/DATA；只有服务器接受 DATA 后返回生成的 Message-ID。
func (s *SMTP) Send(ctx context.Context, message domain.OutgoingEmail) (string, error) {
	id, sender, recipient, data, e := messageMIME(message)
	if e != nil {
		return "", e
	}
	session, e := dialSMTP(ctx, message.Transport)
	if e != nil {
		return "", e
	}
	defer session.Close()
	if e = session.client.Mail(sender); e != nil {
		return "", e
	}
	if e = session.client.Rcpt(string(recipient)); e != nil {
		return "", e
	}
	writer, e := session.client.Data()
	if e != nil {
		return "", e
	}
	if _, e = writer.Write(data); e != nil {
		return "", e
	}
	if e = writer.Close(); e != nil {
		return "", e
	}
	// 原发送器在 DATA 被接受后直接关闭连接，不等待额外 QUIT。
	return id, nil
}
