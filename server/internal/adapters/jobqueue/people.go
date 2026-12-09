package jobqueue

import (
	"context"
	bullmq "github.com/taskforcesh/bullmq-go"
)

// GenerateEditedThumbnails 在 ctx 下为 id 投递原 editor 队列作业，不写任何资产或任务终态。
func (s *ManualJobs) GenerateEditedThumbnails(ctx context.Context, id string) error {
	_, e := addObserved(ctx, s.queues["editor"], "AssetEditThumbnailGeneration", struct {
		ID string `json:"id"`
	}{id}, nil)
	return e
}

// RegenerateClusterPeople 在 ctx 下为 group 投递原强制批量识别任务，去重 ID 沿用全局作业名。
func (s *ManualJobs) RegenerateClusterPeople(ctx context.Context, group string) error {
	_, e := addObserved(ctx, s.queues["facialRecognition"], "FacialRecognitionQueueAll", struct {
		ClusterGroupID string `json:"clusterGroupId"`
		Force          bool   `json:"force"`
	}{group, true}, &bullmq.JobOptions{Deduplication: &bullmq.DeduplicationOptions{ID: "FacialRecognitionQueueAll"}})
	return e
}

// GeneratePersonThumbnail 在 ctx 下为 ownerID/groupID 投递原缩略图队列的优先级 1 任务，无人工去重键。
func (s *ManualJobs) GeneratePersonThumbnail(ctx context.Context, ownerID, groupID string) (string, error) {
	job, e := addObserved(ctx, s.queues["thumbnailGeneration"], "PersonGenerateThumbnail", struct {
		OwnerID       string `json:"ownerId"`
		PersonGroupID string `json:"personGroupId"`
	}{ownerID, groupID}, &bullmq.JobOptions{Priority: bullmq.Int64(1)})
	if e != nil {
		return "", e
	}
	return job.ID, nil
}
