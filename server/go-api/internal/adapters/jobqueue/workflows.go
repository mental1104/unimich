package jobqueue

import "context"

// EnqueueWorkflow 在 ctx 下把 workflowID/assetID/trigger 送入原 workflow 队列，无额外去重、优先级或伪终态。
func (s *ManualJobs) EnqueueWorkflow(ctx context.Context, workflowID, assetID, trigger string) error {
	_, e := addObserved(ctx, s.queues["workflow"], "WorkflowAssetTrigger", struct {
		WorkflowID string `json:"workflowId"`
		AssetID    string `json:"assetId"`
		Trigger    string `json:"trigger"`
	}{workflowID, assetID, trigger}, nil)
	return e
}
