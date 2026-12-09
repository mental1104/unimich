package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"path"
	"strings"
)

// WorkerNotifications 迁移原通知队列四个主体；本地通知、事件、邮件派发分别提交，不新增收件人授权规则。
type WorkerNotifications struct {
	store    ports.WorkerNotificationStore
	config   ports.WorkerNotificationConfig
	renderer ports.WorkerNotificationRenderer
	jobs     ports.WorkerNotificationJobs
	events   ports.WorkerNotificationEvents
	smtp     ports.WorkerNotificationSMTP
}

// NewWorkerNotifications 借用六类端口，不连接 SMTP 或创建任务；关闭由角色装配层负责。
func NewWorkerNotifications(store ports.WorkerNotificationStore, config ports.WorkerNotificationConfig, renderer ports.WorkerNotificationRenderer, jobs ports.WorkerNotificationJobs, events ports.WorkerNotificationEvents, smtp ports.WorkerNotificationSMTP) *WorkerNotifications {
	return &WorkerNotifications{store, config, renderer, jobs, events, smtp}
}

// WorkerNotificationPolicy 沿 cached 读取 ctx 下共享配置，保留原外部域名回退和独立 SMTP 发送配置。
func (s *ServerInfo) WorkerNotificationPolicy(ctx context.Context, cached bool) (ports.WorkerNotificationPolicy, error) {
	value, err := s.WorkerConfiguration(ctx, cached)
	if err != nil {
		return ports.WorkerNotificationPolicy{}, err
	}
	text := func(keys ...string) string { v, _ := configValue(value, keys...).(string); return v }
	flag := func(keys ...string) bool { v, _ := configValue(value, keys...).(bool); return v }
	base := text("server", "externalDomain")
	if base == "" {
		base = "https://my.immich.app"
	}
	raw, err := json.Marshal(configValue(value, "notifications", "smtp", "transport"))
	if err != nil {
		return ports.WorkerNotificationPolicy{}, err
	}
	var transport domain.SMTPTransport
	if err := json.Unmarshal(raw, &transport); err != nil {
		return ports.WorkerNotificationPolicy{}, err
	}
	return ports.WorkerNotificationPolicy{BaseURL: base, WelcomeTemplate: text("templates", "email", "welcomeTemplate"), AlbumInviteTemplate: text("templates", "email", "albumInviteTemplate"), AlbumUpdateTemplate: text("templates", "email", "albumUpdateTemplate"), SMTPEnabled: flag("notifications", "smtp", "enabled"), From: text("notifications", "smtp", "from"), ReplyTo: text("notifications", "smtp", "replyTo"), Transport: transport}, nil
}

// workerNotificationEmailAllowed 合并用户原 preferences 的邮件开关；省略字段保留 true，显式 null/false 遵循原 truthy。
func workerNotificationEmailAllowed(user ports.WorkerNotificationUser, kind string) (bool, error) {
	enabled, selected := any(true), any(true)
	for _, item := range user.Metadata {
		if item.Key != "preferences" {
			continue
		}
		var partial any
		if err := json.Unmarshal(item.Value, &partial); err != nil {
			return false, err
		}
		object, ok := partial.(map[string]any)
		if !ok {
			return true, nil
		}
		if v, exists := object["emailNotifications"]; exists {
			if v == nil {
				return false, errors.New("invalid email notification preferences")
			}
			if fields, ok := v.(map[string]any); ok {
				if v, ok := fields["enabled"]; ok {
					enabled = v
				}
				if v, ok := fields[kind]; ok {
					selected = v
				}
			} else {
				return false, nil
			}
		}
		if v, ok := object["emailNotifications.enabled"]; ok {
			enabled = v
		}
		if v, ok := object["emailNotifications."+kind]; ok {
			selected = v
		}
		break
	}
	return workerPayloadTruthy(enabled) && workerPayloadTruthy(selected), nil
}

// thumbnail 在 ctx 下仅当原查询恰好返回一行时产生 inline 附件，不读取文件或添加访问权限过滤。
func (s *WorkerNotifications) thumbnail(ctx context.Context, album ports.WorkerNotificationAlbum) ([]ports.WorkerNotificationAttachment, error) {
	if album.ThumbnailAssetID == nil || *album.ThumbnailAssetID == "" {
		return nil, nil
	}
	paths, err := s.store.WorkerNotificationThumbnailPaths(ctx, *album.ThumbnailAssetID)
	if err != nil {
		return nil, err
	}
	if len(paths) != 1 {
		return nil, nil
	}
	file := paths[0]
	base := path.Base(strings.TrimRight(file, "/"))
	ext := path.Ext(base)
	if ext == base || base == ".." {
		ext = ""
	}
	if ext == "" && strings.HasPrefix(file, ".") && !strings.Contains(file[1:], ".") {
		ext = file
	}
	return []ports.WorkerNotificationAttachment{{Filename: "album-thumbnail" + ext, Path: file, CID: "album-thumbnail"}}, nil
}

// local 在 ctx 下先写通知再发布原 owner 房间事件；发布失败不能回滚已写入的通知。
func (s *WorkerNotifications) local(ctx context.Context, album ports.WorkerNotificationAlbum, recipient string, invite bool, sender *string) error {
	kind, level, title, description := "AlbumUpdate", "info", "Shared Album Update", "New media has been added to the album ("+album.Name+")"
	if invite {
		kind, level, title = "AlbumInvite", "success", "Shared Album Invitation"
		name := "undefined"
		if sender != nil {
			name = *sender
		}
		description = name + " shared an album (" + album.Name + ") with you"
	}
	raw, err := json.Marshal(map[string]string{"albumId": album.ID})
	if err != nil {
		return err
	}
	// 原调用先 JSON.stringify 再经 Kysely JSON 插件写入，实际 data 是 JSON 字符串，不能擅自改成对象。
	encoded, err := json.Marshal(string(raw))
	if err != nil {
		return err
	}
	notification, err := s.store.WorkerCreateNotification(ctx, domain.NotificationCreate{UserID: recipient, Type: kind, Level: level, Title: title, Description: &description, Data: encoded})
	if err != nil {
		return err
	}
	return s.events.NotifyWorkerNotification(ctx, recipient, notification)
}

// HandleWorkerJob 在 ctx 下执行原四任务，保留读取顺序、偏好短路和本地通知先于邮件的部分提交语义。
func (s *WorkerNotifications) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "notifications" {
		return "", errors.New("unsupported worker notification job")
	}
	switch job.Name {
	case "NotifyUserSignup", "NotifyAlbumInvite", "NotifyAlbumUpdate", "SendMail":
	default:
		return "", errors.New("unsupported worker notification job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if job.Name == "SendMail" {
		policy, err := s.config.WorkerNotificationPolicy(ctx, false)
		if err != nil {
			return "", err
		}
		if !policy.SMTPEnabled {
			return domain.WorkerJobSkipped, nil
		}
		var mail ports.WorkerNotificationMail
		if err := json.Unmarshal(job.Data, &mail); err != nil {
			return "", err
		}
		if err := s.smtp.SendWorkerNotification(ctx, policy, mail); err != nil {
			return "", err
		}
		return domain.WorkerJobSuccess, nil
	}
	var data struct {
		ID          string  `json:"id"`
		RecipientID string  `json:"recipientId"`
		SenderName  *string `json:"senderName"`
		Password    *string `json:"password"`
	}
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	if job.Name == "NotifyUserSignup" {
		user, err := s.store.WorkerNotificationUser(ctx, data.ID)
		if err != nil {
			return "", err
		}
		if user == nil {
			return domain.WorkerJobSkipped, nil
		}
		policy, err := s.config.WorkerNotificationPolicy(ctx, true)
		if err != nil {
			return "", err
		}
		variables := map[string]string{"baseUrl": policy.BaseURL, "displayName": user.Name, "username": user.Email}
		if data.Password != nil {
			variables["password"] = *data.Password
		}
		rendered, err := s.renderer.RenderWorkerNotification(ctx, "welcome", policy.WelcomeTemplate, variables)
		if err != nil {
			return "", err
		}
		if err := s.jobs.QueueWorkerNotificationMail(ctx, ports.WorkerNotificationMail{To: user.Email, Subject: "Welcome to Immich", HTML: rendered.HTML, Text: rendered.Text}); err != nil {
			return "", err
		}
		return domain.WorkerJobSuccess, nil
	}
	album, err := s.store.WorkerNotificationAlbum(ctx, data.ID)
	if err != nil {
		return "", err
	}
	if album == nil {
		return domain.WorkerJobSkipped, nil
	}
	recipient, err := s.store.WorkerNotificationUser(ctx, data.RecipientID)
	if err != nil {
		return "", err
	}
	if recipient == nil {
		return domain.WorkerJobSkipped, nil
	}
	invite := job.Name == "NotifyAlbumInvite"
	if err := s.local(ctx, *album, data.RecipientID, invite, data.SenderName); err != nil {
		return "", err
	}
	// Invite 在读附件/配置前检查偏好；Update 必须先读附件/配置再重新读取收件人，不合并两条路径。
	if invite {
		allowed, err := workerNotificationEmailAllowed(*recipient, "albumInvite")
		if err != nil {
			return "", err
		}
		if !allowed {
			return domain.WorkerJobSkipped, nil
		}
	}
	attachments, err := s.thumbnail(ctx, *album)
	if err != nil {
		return "", err
	}
	policy, err := s.config.WorkerNotificationPolicy(ctx, false)
	if err != nil {
		return "", err
	}
	if !invite {
		recipient, err = s.store.WorkerNotificationUser(ctx, data.RecipientID)
		if err != nil {
			return "", err
		}
		if recipient == nil {
			return domain.WorkerJobSkipped, nil
		}
		allowed, err := workerNotificationEmailAllowed(*recipient, "albumUpdate")
		if err != nil {
			return "", err
		}
		if !allowed {
			return domain.WorkerJobSkipped, nil
		}
	}
	variables := map[string]string{"baseUrl": policy.BaseURL, "albumId": album.ID, "albumName": album.Name, "recipientName": recipient.Name}
	if data.SenderName != nil {
		variables["senderName"] = *data.SenderName
	}
	if len(attachments) == 1 {
		variables["cid"] = attachments[0].CID
	}
	template, custom, subject := "album-update", policy.AlbumUpdateTemplate, "New media has been added to an album - "+album.Name
	if invite {
		template, custom, subject = "album-invite", policy.AlbumInviteTemplate, "You have been added to a shared album - "+album.Name
	}
	rendered, err := s.renderer.RenderWorkerNotification(ctx, template, custom, variables)
	if err != nil {
		return "", err
	}
	if err := s.jobs.QueueWorkerNotificationMail(ctx, ports.WorkerNotificationMail{To: recipient.Email, Subject: subject, HTML: rendered.HTML, Text: rendered.Text, ImageAttachments: attachments}); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
