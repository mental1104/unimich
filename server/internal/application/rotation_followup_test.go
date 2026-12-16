package application

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
)

type rotationProbe struct {
	ports.WorkerFollowUpStore
	jobs  []ports.QueuedJob
	stage string
}

func (*rotationProbe) WorkerFollowUpAsset(context.Context, string) (*ports.WorkerFollowUpAsset, error) {
	return &ports.WorkerFollowUpAsset{}, nil
}
func (*rotationProbe) WorkerFollowUpEdits(context.Context, string) (json.RawMessage, error) {
	return json.RawMessage("[]"), nil
}
func (*rotationProbe) SendWorkerFollowUp(context.Context, string, string, json.RawMessage) error {
	return nil
}
func (p *rotationProbe) QueueWorkerFollowUpTasks(_ context.Context, stage string, _ []string) error {
	p.stage = stage
	return nil
}
func (p *rotationProbe) QueueWorkerFollowUps(_ context.Context, j []ports.QueuedJob) error {
	p.jobs = j
	return nil
}
func TestRotationFollowUp(t *testing.T) {
	for _, status := range []domain.WorkerJobOutcome{domain.WorkerJobSuccess, domain.WorkerJobSkipped, domain.WorkerJobFailed} {
		p := &rotationProbe{}
		s := WorkerFollowUp{store: p, jobs: p, events: p}
		job := ports.QueuedJob{Name: "AssetEditThumbnailGeneration", Data: json.RawMessage(`{"id":"edited"}`)}
		if err := s.AfterWorkerJob(t.Context(), job, status); err != nil {
			t.Fatal(err)
		}
		if status == domain.WorkerJobSuccess {
			if p.stage != "smart-search" || len(p.jobs) != 1 || p.jobs[0].Name != "SmartSearch" || string(p.jobs[0].Data) != string(job.Data) {
				t.Fatal(p.jobs, p.stage)
			}
		} else if len(p.jobs) != 0 {
			t.Fatal(status, p.jobs)
		}
	}
}
