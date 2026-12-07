package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// WorkflowStore 对接原工作流及步骤/日志；ctx 取消传播数据库，不编写执行日志或载入 WASM。
type WorkflowStore interface {
	// WorkflowOwned 检查 owner 对 id 的原权限；管理员没有跨用户绕过。
	WorkflowOwned(ctx context.Context, owner, id string) (bool, error)
	// Workflows 查询 owner/query；owner=nil 仅在应用已授权的单项读取中使用。
	Workflows(ctx context.Context, owner *string, query domain.WorkflowQuery) ([]domain.Workflow, error)
	// CreateWorkflow 在事务内创建 owner 的 input 和已解析 steps，返回真实工作流。
	CreateWorkflow(ctx context.Context, owner string, input domain.WorkflowWrite) (domain.Workflow, error)
	// UpdateWorkflow 在事务内更新 id/input，logging=false 同时清日志，替换步骤保留原 FK 日志行为。
	UpdateWorkflow(ctx context.Context, id string, input domain.WorkflowWrite) (domain.Workflow, error)
	// DeleteWorkflow 删除已授权 id，并由原 FK 级联清理步骤和日志。
	DeleteWorkflow(ctx context.Context, id string) error
	// WorkflowMethods 读取原插件方法和类型，不因 enabled 或请求版本过滤。
	WorkflowMethods(ctx context.Context) ([]domain.WorkflowMethod, error)
	// WorkflowLogs 读取 id/query 的实际 worker 日志，不填充虚构执行结果。
	WorkflowLogs(ctx context.Context, id string, query domain.WorkflowLogQuery) ([]domain.WorkflowLog, error)
	// WorkflowTriggerIDs 返回 owner/trigger 的原顺序工作流 ID，含 disabled 项，由 worker 检查执行状态。
	WorkflowTriggerIDs(ctx context.Context, owner, trigger string) ([]string, error)
}

// WorkflowJobs 负责与原 worker 的工作流任务协议对接，不在 API 进程执行插件代码。
type WorkflowJobs interface {
	// EnqueueWorkflow 在 ctx 下生产 workflowID/assetID/trigger 原负载，无额外去重。
	EnqueueWorkflow(ctx context.Context, workflowID, assetID, trigger string) error
}

// WorkflowEvents 将原 API 资产事件映射为工作流生产，元数据/OCR 事件仍来自原 worker。
type WorkflowEvents interface {
	// Trigger 在 ctx 下分派 owner/assetID 的 trigger，实际提交失败向调用者传播。
	Trigger(ctx context.Context, owner, assetID, trigger string) error
}
