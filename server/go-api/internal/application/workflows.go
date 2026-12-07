package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"regexp"
	"strings"
)

// Workflows 处理原工作流管理和 API 资产触发事件，插件执行及日志仍由原 worker 完成。
type Workflows struct {
	store ports.WorkflowStore
	jobs  ports.WorkflowJobs
}

// NewWorkflows 为 store/jobs 装配用例，不负责连接或插件实例生命周期。
func NewWorkflows(store ports.WorkflowStore, jobs ports.WorkflowJobs) *Workflows {
	return &Workflows{store, jobs}
}

// WorkflowTriggers 按原 triggerMap 插入顺序提供四个触发器，调用者得到独立切片以免修改全局状态。
func WorkflowTriggers() []string {
	return []string{"AssetCreate", "AssetMetadataExtraction", "AssetOcrExtraction", "AssetTagged"}
}

// require 在 ctx 下检查 actor 对 id/permission 的实际归属；保留 UUID 集合精确大小写规则。
func (s *Workflows) require(ctx context.Context, actor domain.Actor, id, permission string) error {
	ok, e := s.store.WorkflowOwned(ctx, actor.User.ID, id)
	if e != nil {
		return e
	}
	if !ok || strings.ToLower(id) != id {
		return fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	return nil
}

// Search 在 ctx 下只列 actor 的 query 结果，不提升管理员为全局查询者。
func (s *Workflows) Search(ctx context.Context, actor domain.Actor, query domain.WorkflowQuery) ([]domain.Workflow, error) {
	return s.store.Workflows(ctx, &actor.User.ID, query)
}

// Get 在 ctx 下按 permission 检查 actor 对 id 的资源访问，share/read 共用原 workflow.read。
func (s *Workflows) Get(ctx context.Context, actor domain.Actor, id, permission string) (domain.Workflow, error) {
	if e := s.require(ctx, actor, id, permission); e != nil {
		return domain.Workflow{}, e
	}
	rows, e := s.store.Workflows(ctx, nil, domain.WorkflowQuery{ID: &id})
	if e != nil {
		return domain.Workflow{}, e
	}
	if len(rows) == 0 {
		return domain.Workflow{}, fault(domain.Invalid, "Workflow not found")
	}
	return rows[0], nil
}

// workflowMethodPattern 对齐源 parseMethodString；版本可省略或为空，解析后仍只按插件名和方法名查找。
var workflowMethodPattern = regexp.MustCompile(`^([^@#\s]+)(?:@([^#\s]*))?#([^@#\s]+)$`)

// resolveSteps 在 ctx 下解析 input 的步骤，trigger 已通过 DTO；只验证方法类型，不虚构配置 schema 校验。
func (s *Workflows) resolveSteps(ctx context.Context, input *domain.WorkflowWrite, trigger string) error {
	if input.Steps == nil {
		return nil
	}
	methods, e := s.store.WorkflowMethods(ctx)
	if e != nil {
		return e
	}
	steps := make([]domain.WorkflowStep, 0, len(*input.Steps))
	for _, step := range *input.Steps {
		parts := workflowMethodPattern.FindStringSubmatch(step.Method)
		var resolved *domain.WorkflowMethod
		if len(parts) > 0 {
			for i := range methods {
				method := &methods[i]
				if method.PluginName == parts[1] && method.Name == parts[3] {
					resolved = method
					break
				}
			}
		}
		if resolved == nil {
			return fault(domain.Invalid, "Unknown method "+step.Method)
		}
		compatible := false
		for _, kind := range resolved.Types {
			if kind == "AssetV1" {
				compatible = true
			}
		}
		if !compatible {
			return fault(domain.Invalid, "Method \""+step.Method+"\" is incompatible with workflow trigger: \""+trigger+"\"")
		}
		step.MethodID = resolved.ID
		steps = append(steps, step)
	}
	input.Steps = &steps
	return nil
}

// Create 在 ctx 下为 actor 事务创建 input；源服务创建响应总是返回空 steps，即使步骤已经持久化。
func (s *Workflows) Create(ctx context.Context, actor domain.Actor, input domain.WorkflowWrite) (domain.Workflow, error) {
	if e := s.resolveSteps(ctx, &input, *input.Trigger); e != nil {
		return domain.Workflow{}, e
	}
	workflow, e := s.store.CreateWorkflow(ctx, actor.User.ID, input)
	workflow.Steps = []domain.WorkflowStep{}
	return workflow, e
}

// Update 在 ctx 下授权 actor/id，再按新 trigger 或当前 trigger 验证 input 步骤；不传 steps 时不复验已有步骤。
func (s *Workflows) Update(ctx context.Context, actor domain.Actor, id string, input domain.WorkflowWrite) (domain.Workflow, error) {
	current, e := s.Get(ctx, actor, id, "workflow.update")
	if e != nil {
		return domain.Workflow{}, e
	}
	trigger := current.Trigger
	if input.Trigger != nil {
		trigger = *input.Trigger
	}
	if e = s.resolveSteps(ctx, &input, trigger); e != nil {
		return domain.Workflow{}, e
	}
	return s.store.UpdateWorkflow(ctx, id, input)
}

// Delete 在 ctx 下校验 actor 对 id 的资源权限，再执行原级联删除。
func (s *Workflows) Delete(ctx context.Context, actor domain.Actor, id string) error {
	if e := s.require(ctx, actor, id, "workflow.delete"); e != nil {
		return e
	}
	return s.store.DeleteWorkflow(ctx, id)
}

// Logs 在 ctx 下读取 actor/id 的 query 日志，scope 由 HTTP 层独立校验，不要求额外 workflow.read。
func (s *Workflows) Logs(ctx context.Context, actor domain.Actor, id string, query domain.WorkflowLogQuery) ([]domain.WorkflowLog, error) {
	if e := s.require(ctx, actor, id, "workflow.logs"); e != nil {
		return nil, e
	}
	return s.store.WorkflowLogs(ctx, id, query)
}

// Trigger 在 ctx 下为 owner/assetID 的 trigger 逐一投递真实原任务，不把作业受理当成执行完成。
func (s *Workflows) Trigger(ctx context.Context, owner, assetID, trigger string) error {
	ids, e := s.store.WorkflowTriggerIDs(ctx, owner, trigger)
	if e != nil {
		return e
	}
	for _, id := range ids {
		if e = s.jobs.EnqueueWorkflow(ctx, id, assetID, trigger); e != nil {
			return e
		}
	}
	return nil
}
