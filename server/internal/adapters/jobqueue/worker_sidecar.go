package jobqueue

import (
	"context"
	bullmq "github.com/taskforcesh/bullmq-go"
)

// QueueWorkerSidecarChecks 在 ctx 下按 ids 原顺序 addBulk；无 jobId 去重，不改默认次数/清理策略。
func (s *Sidecar) QueueWorkerSidecarChecks(ctx context.Context, ids []string) error {
	jobs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		jobs[i] = bullmq.JobSpec{Name: "SidecarCheck", Data: struct {
			ID string `json:"id"`
		}{id}}
	}
	_, err := s.queue.AddBulk(ctx, jobs)
	return err
}
