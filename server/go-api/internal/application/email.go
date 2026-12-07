package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// EmailPreviews 管理原通知模板预览的配置回退规则，渲染格式由原生适配器负责。
type EmailPreviews struct {
	policy   ports.EmailPolicy
	renderer ports.EmailTemplateRenderer
}

// NewEmailPreviews 注入 policy/renderer，不创建邮件传输器或连接外部服务。
func NewEmailPreviews(policy ports.EmailPolicy, renderer ports.EmailTemplateRenderer) *EmailPreviews {
	return &EmailPreviews{policy, renderer}
}

// Preview 在 ctx 下为 name 选择 custom 或当前配置模板，保留 album-update 使用 albumInviteTemplate 的原行为。
func (s *EmailPreviews) Preview(ctx context.Context, name, custom string) (string, error) {
	settings, e := s.policy.EmailSettings(ctx)
	if e != nil {
		return "", e
	}
	if custom == "" {
		switch name {
		case "welcome":
			custom = settings.WelcomeTemplate
		case "album-invite", "album-update":
			custom = settings.AlbumInviteTemplate
		}
	}
	return s.renderer.Preview(ctx, name, settings.ExternalDomain, custom)
}

// EmailSettings 在 ctx 下从原配置合并结果读取模板字符串，空外部地址回退到原默认域名。
func (s *ServerInfo) EmailSettings(ctx context.Context) (domain.EmailSettings, error) {
	cfg, e := s.Configuration(ctx, "admin", false)
	if e != nil {
		return domain.EmailSettings{}, e
	}
	base, _ := configValue(cfg, "server", "externalDomain").(string)
	if base == "" {
		base = "https://my.immich.app"
	}
	welcome, _ := configValue(cfg, "templates", "email", "welcomeTemplate").(string)
	invite, _ := configValue(cfg, "templates", "email", "albumInviteTemplate").(string)
	update, _ := configValue(cfg, "templates", "email", "albumUpdateTemplate").(string)
	return domain.EmailSettings{ExternalDomain: base, WelcomeTemplate: welcome, AlbumInviteTemplate: invite, AlbumUpdateTemplate: update}, nil
}

// TestEmails 先验证 SMTP，再读取当前配置、渲染并投递，保留两个连接阶段及原错误边界。
type TestEmails struct {
	users    ports.EmailUserStore
	policy   ports.EmailPolicy
	renderer ports.TestEmailRenderer
	smtp     ports.SMTPClient
}

// NewTestEmails 注入 users/policy/renderer/smtp，构造时不连接邮件服务器。
func NewTestEmails(users ports.EmailUserStore, policy ports.EmailPolicy, renderer ports.TestEmailRenderer, smtp ports.SMTPClient) *TestEmails {
	return &TestEmails{users, policy, renderer, smtp}
}

// Send 在 ctx 下向 actor 当前真实地址发送 input 测试邮件；verify 失败为固定 400，后续失败由传输层包装 500。
func (s *TestEmails) Send(ctx context.Context, actor domain.Actor, input domain.TestEmailInput) (string, error) {
	user, e := s.users.UserByID(ctx, actor.User.ID)
	if e != nil {
		return "", e
	}
	if e = s.smtp.Verify(ctx, input.Transport); e != nil {
		return "", fault(domain.Invalid, "Failed to verify SMTP configuration")
	}
	settings, e := s.policy.EmailSettings(ctx)
	if e != nil {
		return "", e
	}
	content, e := s.renderer.Test(ctx, settings.ExternalDomain, user.Name)
	if e != nil {
		return "", e
	}
	return s.smtp.Send(ctx, domain.OutgoingEmail{From: input.From, To: user.Email, Subject: "Test email from Immich", Content: content, Transport: input.Transport})
}
