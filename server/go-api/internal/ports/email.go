package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// EmailPolicy 读取实时生效的模板与服务器外部地址，不使用启动时冻结配置。
type EmailPolicy interface {
	// EmailSettings 在 ctx 下返回当前模板与外部地址，不产生 SMTP 通信。
	EmailSettings(ctx context.Context) (domain.EmailSettings, error)
}

// EmailTemplateRenderer 在原生 Go 中渲染管理员预览，不依赖 TS API 或 worker 进程。
type EmailTemplateRenderer interface {
	// Preview 在 ctx 下将 name/baseURL/custom 渲染为 HTML；未知模板名沿用原空字符串行为。
	Preview(ctx context.Context, name, baseURL, custom string) (string, error)
}

// EmailUserStore 在发送前重新加载有效用户，避免使用会话中陈旧的收件地址。
type EmailUserStore interface {
	UserByID(context.Context, string) (domain.User, error)
}

// TestEmailRenderer 提供原测试邮件布局，显示名称和 URL 是动态数据，不使用模板预览的固定示例身份。
type TestEmailRenderer interface {
	Test(context.Context, string, string) (domain.RenderedEmail, error)
}

// SMTPClient 区分原 verify 与 send 的两个连接阶段，不以 HTTP 200 假造实际投递。
type SMTPClient interface {
	// Verify 在 ctx 下完成 SMTP 问候、可选 TLS 与认证，不提交邮件。
	Verify(ctx context.Context, transport domain.SMTPTransport) error
	// Send 在 ctx 下提交 message 的实际 MIME；返回原响应使用的 Message-ID。
	Send(ctx context.Context, message domain.OutgoingEmail) (string, error)
}
