package domain

import (
	"encoding/json"
	"time"
)

// Workflow 保存原工作流公开字段，步骤按 order 排列，不包含 owner 或插件 WASM。
type Workflow struct {
	ID          string         `json:"id"`
	Trigger     string         `json:"trigger"`
	Name        *string        `json:"name"`
	Description *string        `json:"description"`
	CreatedAt   time.Time      `json:"createdAt"`
	UpdatedAt   time.Time      `json:"updatedAt"`
	Enabled     bool           `json:"enabled"`
	Logging     bool           `json:"logging"`
	Steps       []WorkflowStep `json:"steps"`
}

// WorkflowStep 是已解析的公开配置，Config 允许任意 JSON 对象或 null，方法配置 schema 不在原 API 中验证。
type WorkflowStep struct {
	Method   string          `json:"method"`
	Config   json.RawMessage `json:"config"`
	Enabled  bool            `json:"enabled"`
	MethodID string          `json:"-"`
}

// WorkflowWrite 区分字段省略、显式 null 和 steps=[]；仅父字段写入才刷新父更新时间。
type WorkflowWrite struct {
	Trigger, Name, Description *string
	Enabled, Logging           *bool
	SetName, SetDescription    bool
	Steps                      *[]WorkflowStep
}

// WorkflowQuery 的 Name/Description/Logging 虽在源 DTO 接受，但原仓库查询忽略，不承接这些筛选。
type WorkflowQuery struct {
	ID, Trigger *string
	Enabled     *bool
}

// WorkflowMethod 是原公开插件方法的验证投影，ID 用于 FK，不参与方法版本选择。
type WorkflowMethod struct {
	ID, Name, PluginName string
	Types                []string
}

// WorkflowLog 保存 worker 的真实执行记录，Step 缺失时 HTTP 省略 lastStep。
type WorkflowLog struct {
	ID            string           `json:"id"`
	CreatedAt     time.Time        `json:"createdAt"`
	Result        string           `json:"result"`
	TriggerDataID *string          `json:"triggerDataId"`
	Step          *WorkflowLogStep `json:"step"`
}

// WorkflowLogStep 沿用源 pluginId#methodName 和原零起始 index，不伪造与 DTO 注释一致的一起始索引。
type WorkflowLogStep struct {
	Index  int32  `json:"index"`
	Method string `json:"method"`
}

// WorkflowLogQuery 的 Before 严格小于时间，Limit 为正安全整数，不默认无限查询。
type WorkflowLogQuery struct {
	Result *string
	Before *time.Time
	Limit  int64
}
