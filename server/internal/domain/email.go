package domain

// EmailSettings 是当前邮件模板配置的领域投影，不把整个管理员配置或 SMTP 凭据传给渲染器。
type EmailSettings struct{ ExternalDomain, WelcomeTemplate, AlbumInviteTemplate, AlbumUpdateTemplate string }

// SMTPTransport 是一次测试邮件提供的连接参数；凭据只在内存中传到传输器，不进入进程参数或日志。
type SMTPTransport struct {
	Host               string
	Port               int
	Secure, IgnoreCert bool
	Username, Password string
}

// TestEmailInput 对应原 SMTP DTO；Enabled 不阻止手工测试，ReplyTo 由原仓库忽略，保持该行为。
type TestEmailInput struct {
	Enabled       bool
	From, ReplyTo string
	Transport     SMTPTransport
}

// RenderedEmail 保存原邮件的 HTML 与纯文本两种表示，不包含 SMTP 凭据。
type RenderedEmail struct{ HTML, Text string }

// OutgoingEmail 是一次测试邮件的已解析业务数据，传输器负责生成 MIME 和 Message-ID。
type OutgoingEmail struct {
	From, To, Subject string
	Content           RenderedEmail
	Transport         SMTPTransport
}
