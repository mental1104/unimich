package jobqueue

import (
	"context"
	"errors"
)

// WorkerWorkflowNotifications 复用通知生产连接，但保留插件宿主只有 user.id 的原 AuthDto 投影。
type WorkerWorkflowNotifications struct{ *ManualJobs }

// NewWorkerWorkflowNotifications 借用 jobs；相册更新调度沿原生产端，连接仍由 jobs 装配方关闭。
func NewWorkerWorkflowNotifications(jobs *ManualJobs) *WorkerWorkflowNotifications {
	return &WorkerWorkflowNotifications{ManualJobs: jobs}
}

// InviteAlbum 在ctx下投递插件创建共享相册的邀请；原 auth.user.name 是 undefined，因此省略 senderName。
func (s *WorkerWorkflowNotifications) InviteAlbum(ctx context.Context, album, recipient, _ string) error {
	queue := s.queues["notifications"]
	if queue == nil {
		return errors.New("notification queue is unavailable")
	}
	_, err := addObserved(ctx, queue, "NotifyAlbumInvite", struct {
		ID          string `json:"id"`
		RecipientID string `json:"recipientId"`
	}{album, recipient}, nil)
	return err
}
