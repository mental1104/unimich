package events

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strconv"
	"time"
)

// smtpCredentials 在服务器声明支持 PLAIN 时提供 SMTP 校验身份；不发送邮件，也不在错误中带凭据。
type smtpCredentials struct{ username, password string }

// Start 以 serverInfo 宣告的认证机制协商；返回 PLAIN 数据，由连接 TLS 策略控制传输安全。
func (a smtpCredentials) Start(serverInfo *smtp.ServerInfo) (string, []byte, error) {
	return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
}

// Next 处理服务器 challenge；PLAIN 正常无需后续 challenge，more 为 true 时拒绝未知认证序列。
func (a smtpCredentials) Next(challenge []byte, more bool) ([]byte, error) {
	if more {
		return nil, fmt.Errorf("unexpected SMTP challenge")
	}
	return nil, nil
}

// VerifySMTP 在 ctx 的最长 15 秒内完成 transport 的 SMTP greeting/EHLO/TLS/认证与 QUIT，不发 MAIL/DATA。
// transport 来自已通过 DTO 校验的管理员配置；连接与认证失败由应用层统一脱敏。
func (b *ConfigBus) VerifySMTP(ctx context.Context, transport map[string]any) error {
	host, _ := transport["host"].(string)
	port, _ := transport["port"].(float64)
	address := net.JoinHostPort(host, strconv.Itoa(int(port)))
	timeout, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tlsConfig := &tls.Config{ServerName: host, InsecureSkipVerify: transport["ignoreCert"] == true}
	dialer := &net.Dialer{}
	var connection net.Conn
	var e error
	if transport["secure"] == true {
		connection, e = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(timeout, "tcp", address)
	} else {
		connection, e = dialer.DialContext(timeout, "tcp", address)
	}
	if e != nil {
		return e
	}
	defer connection.Close()
	if deadline, ok := timeout.Deadline(); ok {
		_ = connection.SetDeadline(deadline)
	}
	stop := context.AfterFunc(timeout, func() { _ = connection.Close() })
	defer stop()
	client, e := smtp.NewClient(connection, host)
	if e != nil {
		return e
	}
	defer client.Close()
	if transport["secure"] != true {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if e = client.StartTLS(tlsConfig); e != nil {
				return e
			}
		}
	}
	username, _ := transport["username"].(string)
	password, _ := transport["password"].(string)
	if username != "" && password != "" {
		if e = client.Auth(smtpCredentials{username, password}); e != nil {
			return e
		}
	}
	return client.Quit()
}
