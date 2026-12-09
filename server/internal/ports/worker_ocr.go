package ports

import (
	"context"
	"iter"
	"time"
)

// WorkerOCRPolicy 是共享配置的 OCR 投影；Enabled 同时要求 ML 与 OCR 开启。
type WorkerOCRPolicy struct {
	Enabled                                               bool
	ModelName                                             string
	MinDetectionScore, MinRecognitionScore, MaxResolution float64
}

// WorkerOCRConfig 按 cached 读取共享快照；false 强制刷新，不能把配置错误当作停用。
type WorkerOCRConfig interface {
	WorkerOCRPolicy(ctx context.Context, cached bool) (WorkerOCRPolicy, error)
}

// WorkerOCRAsset 保留原 owner、visibility 与未编辑 preview；软删除资产仍允许显式处理。
type WorkerOCRAsset struct {
	OwnerID, Visibility string
	PreviewFile         *string
}

// WorkerOCRResult 对应 ML 扁平坐标数组；缺少坐标/分数保持 nil，让原 NOT NULL 约束报告错误。
type WorkerOCRResult struct {
	Box       []*float64 `json:"box"`
	BoxScore  []*float64 `json:"boxScore"`
	Text      []*string  `json:"text"`
	TextScore []*float64 `json:"textScore"`
}

// WorkerOCRRow 是插入 asset_ocr 的一行；nil 数值保留原缺少数组项时的数据库失败语义。
type WorkerOCRRow struct {
	X1, Y1, X2, Y2, X3, Y3, X4, Y4 *float64
	BoxScore, TextScore            *float64
	Text                           string
}

// WorkerOCRStore 负责真实候选、OCR 原子替换与独立阶段提交，不修改媒体。
type WorkerOCRStore interface {
	// WorkerOCRAssets 返回 force 控制的候选流；ctx 取消或停止迭代必须释放查询资源。
	WorkerOCRAssets(ctx context.Context, force bool) iter.Seq2[string, error]
	// WorkerOCRAsset 读取 id 的 owner/preview；无资产为 nil，原 scalar 查询错误原样返回。
	WorkerOCRAsset(ctx context.Context, id string) (*WorkerOCRAsset, error)
	// DeleteWorkerOCR 在 ctx 下用同一事务清空 OCR/搜索两表，不删除媒体。
	DeleteWorkerOCR(ctx context.Context) error
	// SaveWorkerOCR 原子替换 id 的 rows/search；空 rows 同时删除搜索行，ctx 取消终止语句。
	SaveWorkerOCR(ctx context.Context, id string, rows []WorkerOCRRow, search string) error
	// MarkWorkerOCR 独立提交 id 的毫秒 now，不覆盖其他阶段时间；ctx 取消传播。
	MarkWorkerOCR(ctx context.Context, id string, now time.Time) error
	// QueueWorkerOCRTasks 为 ids 写 now 排队时间并递增代次，保留 attempts；ctx 取消传播。
	QueueWorkerOCRTasks(ctx context.Context, ids []string, now time.Time) error
	// FailWorkerOCRTask 标记 id 的 cause；失败由调用方决定是否尽力忽略，ctx 不被替换。
	FailWorkerOCRTask(ctx context.Context, id string, cause error) error
}

// WorkerOCRModel 在 ctx 下通过实际图像 multipart 协议预测，不创建 OCR 持久化行。
type WorkerOCRModel interface {
	WorkerOCR(ctx context.Context, path string, policy WorkerOCRPolicy) (WorkerOCRResult, error)
}

// WorkerOCRJobs 批量生产原 Ocr 作业，无按资产去重；阶段账本由应用在投递前提交。
type WorkerOCRJobs interface {
	QueueWorkerOCR(ctx context.Context, ids []string) error
}

// WorkerOCRWorkflowStore 复用现有工作流候选查询，不过滤 disabled 项。
type WorkerOCRWorkflowStore interface {
	WorkflowTriggerIDs(ctx context.Context, owner, trigger string) ([]string, error)
}

// WorkerOCRWorkflowJobs 用同一次 addBulk 生产原事件的全部候选，保留失败时的批次边界。
type WorkerOCRWorkflowJobs interface {
	QueueWorkerOCRWorkflows(ctx context.Context, ids []string, assetID, trigger string) error
}
