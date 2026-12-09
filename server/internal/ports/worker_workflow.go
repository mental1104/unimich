package ports

import (
	"context"
	"encoding/json"
	"fmt"
)

// WorkerWorkflowStep 保存执行查询的步骤顺序和方法能力；Config 保留 JSON null 与任意合法配置。
type WorkerWorkflowStep struct {
	ID            string          `json:"id"`
	PluginID      string          `json:"pluginId"`
	MethodName    string          `json:"methodName"`
	Config        json.RawMessage `json:"config"`
	Types         []string        `json:"types"`
	HostFunctions bool            `json:"hostFunctions"`
	AllowedHosts  []string        `json:"allowedHosts"`
}

// WorkerWorkflowRun 是已启用工作流和已启用步骤的快照；不存在与停用均返回 nil。
type WorkerWorkflowRun struct {
	ID      string               `json:"id"`
	Trigger string               `json:"trigger"`
	Logging bool                 `json:"logging"`
	Steps   []WorkerWorkflowStep `json:"steps"`
}

// WorkerWorkflowPlugin 包含原数据库 WASM，不把公开目录查询误用为可执行插件加载。
type WorkerWorkflowPlugin struct {
	ID, Name, Version string
	Wasm              []byte
	Methods           []WorkerWorkflowStep
}

// WorkerWorkflowStore 只提供运行所需原 SQL；每一步的提交边界由应用控制，不包成跨步骤事务。
type WorkerWorkflowStore interface {
	WorkerWorkflowRun(context.Context, string) (*WorkerWorkflowRun, error)
	WorkerWorkflowAsset(context.Context, string, string) (json.RawMessage, error)
	WorkerWorkflowConfig(context.Context, string, json.RawMessage) error
	WorkerWorkflowLog(context.Context, string, *string, string, string, string) error
	WorkerWorkflowPlugins(context.Context) ([]WorkerWorkflowPlugin, error)
}

// WorkerWorkflowPluginRuntime 运行真实 Extism 方法；host 允许性和 allowedHosts 与本次调用上下文绑定。
type WorkerWorkflowPluginRuntime interface {
	SignWorkerWorkflow(string) (string, error)
	LoadWorkerWorkflowPlugin(context.Context, WorkerWorkflowPlugin, bool) error
	CallWorkerWorkflowPlugin(context.Context, string, bool, string, json.RawMessage, []string) (json.RawMessage, error)
}

// WorkerWorkflowAssetWriter 复用资产编辑业务，包括 EXIF 锁、旁车、权限和客户端事件。
type WorkerWorkflowAssetWriter interface {
	WriteWorkerWorkflowAsset(context.Context, string, string, json.RawMessage) error
}

// WorkerWorkflowHostServices 提供六个原宿主调用；args 为按原 ABI 传入的参数数组，返回原 DTO JSON。
type WorkerWorkflowHostServices interface {
	CallWorkerWorkflowHost(context.Context, string, string, json.RawMessage, []string) (json.RawMessage, error)
}

// WorkerWorkflowHostError 保留宿主 HttpException 状态及原 response；传输映射不应依赖 WASM 运行器实现。
type WorkerWorkflowHostError struct {
	Status  int
	Message any
}

// Error 返回诊断消息；Message 的 JSON 对象/字符串表示由宿主信封完整保留。
func (e *WorkerWorkflowHostError) Error() string { return fmt.Sprint(e.Message) }

// WorkerWorkflowImportStore 保留 PluginImport 会话锁和事务升级边界；清单原始摘要用于整份跳过。
type WorkerWorkflowImportStore interface {
	LockWorkerWorkflowImport(context.Context, func(context.Context) error) error
	WorkerWorkflowManifestKnown(context.Context, []byte) (bool, error)
	ImportWorkerWorkflowPlugin(context.Context, json.RawMessage, []byte, []byte) error
}

// WorkerWorkflowImportFiles 仅读取指定安装目录；调用方决定核心目录及外部插件开关，不扫描用户图库。
type WorkerWorkflowImportFiles interface {
	ReadWorkerWorkflowFile(context.Context, string) ([]byte, error)
	WorkerWorkflowDirectories(context.Context, string) ([]string, error)
}
