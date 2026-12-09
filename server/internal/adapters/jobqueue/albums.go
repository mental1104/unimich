package jobqueue

import (
	"context"
	"errors"
	bullmq "github.com/taskforcesh/bullmq-go"
)

// InviteAlbum 在 ctx 下投递原邀请任务；实际持久化通知、偏好和邮件处理保留在原worker。
func (s *ManualJobs) InviteAlbum(ctx context.Context, albumID, recipientID, senderName string) error {
	queue := s.queues["notifications"]
	if queue == nil {
		return errors.New("notification queue is unavailable")
	}
	_, e := addObserved(ctx, queue, "NotifyAlbumInvite", struct {
		ID          string `json:"id"`
		RecipientID string `json:"recipientId"`
		SenderName  string `json:"senderName"`
	}{albumID, recipientID, senderName}, nil)
	return e
}

// ScheduleAlbumUpdate 在 ctx 下按原相簿/收件人键先移除后重建五分钟任务；不把简单去重替代延迟重置。
// 正在执行的任务移除失败应返回原错误，不能强制完成任务或无限重试。
func (s *ManualJobs) ScheduleAlbumUpdate(ctx context.Context, albumID, recipientID string) error {
	queue := s.queues["notifications"]
	if queue == nil {
		return errors.New("notification queue is unavailable")
	}
	id := albumID + "/" + recipientID
	job, e := queue.Job(ctx, id)
	if e != nil {
		return e
	}
	if job != nil {
		if e = job.Remove(ctx, true); e != nil {
			return e
		}
	}
	_, e = addObserved(ctx, queue, "NotifyAlbumUpdate", struct {
		ID          string `json:"id"`
		RecipientID string `json:"recipientId"`
		Delay       int64  `json:"delay"`
	}{albumID, recipientID, 300000}, &bullmq.JobOptions{JobID: id, Delay: bullmq.Int64(300000)})
	return e
}
