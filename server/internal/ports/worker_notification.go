package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerNotificationUser 是当前未删除用户及原 metadata 快照，偏好在应用层与默认值合并。
type WorkerNotificationUser struct {
	Name, Email string
	Metadata    []struct {
		Key   string
		Value json.RawMessage
	}
}

// WorkerNotificationAlbum 保留通知实际使用的相簿字段；不把队列处理扩展为额外资源授权。
type WorkerNotificationAlbum struct {
	ID, Name         string
	ThumbnailAssetID *string
}

// WorkerNotificationAttachment 是原 SendMail 负载中的文件/CID，文件读取发生在真实发送时。
type WorkerNotificationAttachment struct {
	Filename string `json:"filename"`
	Path     string `json:"path"`
	CID      string `json:"cid"`
}

// WorkerNotificationMail 是原 SendMail 持久化负载，不包含 SMTP 配置。
type WorkerNotificationMail struct {
	To               string                         `json:"to"`
	Subject          string                         `json:"subject"`
	HTML             string                         `json:"html"`
	Text             string                         `json:"text"`
	ImageAttachments []WorkerNotificationAttachment `json:"imageAttachments,omitempty"`
}

// WorkerNotificationPolicy 是共享配置投影；SMTP 参数仅在发送阶段读取，不存入队列。
type WorkerNotificationPolicy struct {
	BaseURL, WelcomeTemplate, AlbumInviteTemplate, AlbumUpdateTemplate string
	SMTPEnabled                                                        bool
	From, ReplyTo                                                      string
	Transport                                                          domain.SMTPTransport
}

// WorkerNotificationConfig 沿 cached 读取共享快照；false 强制刷新，ctx 取消传播。
type WorkerNotificationConfig interface {
	WorkerNotificationPolicy(ctx context.Context, cached bool) (WorkerNotificationPolicy, error)
}

// WorkerNotificationStore 保留原读取和本地通知独立提交，不检查邮件地址是否属于相簿成员。
type WorkerNotificationStore interface {
	// WorkerNotificationUser 在 ctx 下读取未删除 id，缺失为 nil；每次调用都重新读取。
	WorkerNotificationUser(ctx context.Context, id string) (*WorkerNotificationUser, error)
	// WorkerNotificationAlbum 在 ctx 下读取未删除 id，缺失为 nil。
	WorkerNotificationAlbum(ctx context.Context, id string) (*WorkerNotificationAlbum, error)
	// WorkerNotificationThumbnailPaths 返回 id 全部 thumbnail 路径，不额外筛选编辑状态。
	WorkerNotificationThumbnailPaths(ctx context.Context, id string) ([]string, error)
	// WorkerCreateNotification 在 ctx 下提交 input，返回用于原实时事件的实际记录。
	WorkerCreateNotification(ctx context.Context, input domain.NotificationCreate) (domain.Notification, error)
}

// WorkerNotificationRenderer 用原邮件模型渲染 HTML/纯文本，变量只参与数据替换，不执行模板代码。
type WorkerNotificationRenderer interface {
	RenderWorkerNotification(ctx context.Context, template, custom string, variables map[string]string) (domain.RenderedEmail, error)
}

// WorkerNotificationJobs 在 ctx 下提交原 SendMail，无额外去重、延迟或重试。
type WorkerNotificationJobs interface {
	QueueWorkerNotificationMail(ctx context.Context, mail WorkerNotificationMail) error
}

// WorkerNotificationEvents 向 owner 房间发布原 on_notification，错误语义沿原异步传输边界。
type WorkerNotificationEvents interface {
	NotifyWorkerNotification(ctx context.Context, owner string, notification domain.Notification) error
}

// WorkerNotificationSMTP 在 ctx 下执行 SMTP/MIME 和 inline 附件读取，只在 DATA 被接受后成功。
type WorkerNotificationSMTP interface {
	SendWorkerNotification(ctx context.Context, policy WorkerNotificationPolicy, mail WorkerNotificationMail) error
}
