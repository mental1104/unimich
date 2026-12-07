package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// WorkflowOwned 在 ctx 下计算 owner 对 id 的真实数据库归属，管理员不获得额外访问。
func (s *MediaStore) WorkflowOwned(ctx context.Context, owner, id string) (bool, error) {
	return s.q.WorkflowOwned(ctx, sqlcgen.WorkflowOwnedParams{ID: id, OwnerId: owner})
}

// readWorkflows 使用 ctx/q 的同一连接或事务加载 owner/query 的公开投影，空集合返回非 nil 切片。
func readWorkflows(ctx context.Context, q *sqlcgen.Queries, owner *string, query domain.WorkflowQuery) ([]domain.Workflow, error) {
	rows, e := q.ReadWorkflows(ctx, sqlcgen.ReadWorkflowsParams{Owner: owner, ID: query.ID, Trigger: query.Trigger, Enabled: query.Enabled})
	if e != nil {
		return nil, e
	}
	out := make([]domain.Workflow, 0, len(rows))
	for _, raw := range rows {
		var workflow domain.Workflow
		if e = json.Unmarshal(raw, &workflow); e != nil {
			return nil, e
		}
		out = append(out, workflow)
	}
	return out, nil
}

// Workflows 在 ctx 下返回 owner/query 的原创建时间倒序结果，不暗中启用 DTO 中未实现的 name/description 筛选。
func (s *MediaStore) Workflows(ctx context.Context, owner *string, query domain.WorkflowQuery) ([]domain.Workflow, error) {
	return readWorkflows(ctx, s.q, owner, query)
}

// readWorkflow 在 ctx/q 的同一事务中读取 id，缺失为 ErrNotFound；调用者必须已获资源授权。
func readWorkflow(ctx context.Context, q *sqlcgen.Queries, id string) (domain.Workflow, error) {
	rows, e := readWorkflows(ctx, q, nil, domain.WorkflowQuery{ID: &id})
	if e != nil {
		return domain.Workflow{}, e
	}
	if len(rows) == 0 {
		return domain.Workflow{}, ports.ErrNotFound
	}
	return rows[0], nil
}

// replaceWorkflowSteps 在 ctx/q 的事务中整体替换 id 的 steps；nil 保持原状，空列表清空并触发原日志 FK SET NULL。
func replaceWorkflowSteps(ctx context.Context, q *sqlcgen.Queries, id string, steps *[]domain.WorkflowStep) error {
	if steps == nil {
		return nil
	}
	if e := q.ClearWorkflowSteps(ctx, id); e != nil {
		return e
	}
	for index, step := range *steps {
		// 源 config=null 写 SQL NULL；不能把原始 JSON "null" 字节写成 JSONB null 改变数据库空值语义。
		config := step.Config
		if bytes.Equal(bytes.TrimSpace(config), []byte("null")) {
			config = nil
		}
		if e := q.InsertWorkflowStep(ctx, sqlcgen.InsertWorkflowStepParams{WorkflowId: id, PluginMethodId: step.MethodID, Config: config, Enabled: step.Enabled, Order: int32(index)}); e != nil {
			return e
		}
	}
	return nil
}

// CreateWorkflow 在 ctx 的一个事务中写 owner/input，错误回滚父记录及全部步骤，不执行插件。
func (s *MediaStore) CreateWorkflow(ctx context.Context, owner string, input domain.WorkflowWrite) (domain.Workflow, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return domain.Workflow{}, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	id, e := q.CreateWorkflow(ctx, sqlcgen.CreateWorkflowParams{Owner: owner, Trigger: *input.Trigger, Name: input.Name, Description: input.Description, Enabled: input.Enabled, Logging: input.Logging})
	if e != nil {
		return domain.Workflow{}, e
	}
	if e = replaceWorkflowSteps(ctx, q, id, input.Steps); e != nil {
		return domain.Workflow{}, e
	}
	workflow, e := readWorkflow(ctx, q, id)
	if e != nil {
		return domain.Workflow{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return domain.Workflow{}, e
	}
	return workflow, nil
}

// UpdateWorkflow 在 ctx 的事务内写 id/input，logging=false 清日志，即使其余字段均省略；只替步骤不更新父时间。
func (s *MediaStore) UpdateWorkflow(ctx context.Context, id string, input domain.WorkflowWrite) (domain.Workflow, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return domain.Workflow{}, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if input.Logging != nil && !*input.Logging {
		if e = q.ClearWorkflowLogs(ctx, id); e != nil {
			return domain.Workflow{}, e
		}
	}
	if input.Trigger != nil || input.SetName || input.SetDescription || input.Enabled != nil || input.Logging != nil {
		if e = q.UpdateWorkflow(ctx, sqlcgen.UpdateWorkflowParams{ID: id, Trigger: input.Trigger, SetName: input.SetName, Name: input.Name, SetDescription: input.SetDescription, Description: input.Description, Enabled: input.Enabled, Logging: input.Logging}); e != nil {
			return domain.Workflow{}, e
		}
	}
	if e = replaceWorkflowSteps(ctx, q, id, input.Steps); e != nil {
		return domain.Workflow{}, e
	}
	workflow, e := readWorkflow(ctx, q, id)
	if e != nil {
		return domain.Workflow{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return domain.Workflow{}, e
	}
	return workflow, nil
}

// DeleteWorkflow 在 ctx 下删除已授权 id，级联由原迁移 FK 完成，不全局清理任何日志。
func (s *MediaStore) DeleteWorkflow(ctx context.Context, id string) error {
	return s.q.DeleteWorkflow(ctx, id)
}

// WorkflowMethods 在 ctx 下返回原验证用方法投影，版本和 enabled 不影响源解析规则。
func (s *MediaStore) WorkflowMethods(ctx context.Context) ([]domain.WorkflowMethod, error) {
	rows, e := s.q.WorkflowMethods(ctx)
	out := make([]domain.WorkflowMethod, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.WorkflowMethod{ID: row.ID, Name: row.Name, PluginName: row.PluginName, Types: row.Types})
	}
	return out, e
}

// WorkflowLogs 在 ctx 下读取 id/query 的真实 worker 日志，step 已被替换时保持空指针。
func (s *MediaStore) WorkflowLogs(ctx context.Context, id string, query domain.WorkflowLogQuery) ([]domain.WorkflowLog, error) {
	rows, e := s.q.WorkflowLogs(ctx, sqlcgen.WorkflowLogsParams{ID: id, Result: query.Result, Before: query.Before, Take: query.Limit})
	if e != nil {
		return nil, e
	}
	out := make([]domain.WorkflowLog, 0, len(rows))
	for _, raw := range rows {
		var entry domain.WorkflowLog
		if e = json.Unmarshal(raw, &entry); e != nil {
			return nil, e
		}
		out = append(out, entry)
	}
	return out, nil
}

// WorkflowTriggerIDs 在 ctx 下列出 owner/trigger 的候选，保留源 disabled 项入队再由 worker 判断。
func (s *MediaStore) WorkflowTriggerIDs(ctx context.Context, owner, trigger string) ([]string, error) {
	return s.q.WorkflowTriggerIDs(ctx, sqlcgen.WorkflowTriggerIDsParams{OwnerId: owner, Trigger: trigger})
}
