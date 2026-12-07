package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"time"
)

// PhotoEditStore 持久化原工作台版本，不拥有文件、模型进程、媒体上传或资源授权。
// 读取同时限定所有者与源资产，调用者必须先验证当前原片访问权限。
type PhotoEditStore interface {
	// PhotoEditProjects 在ctx取消/超时下终止查询，返回ownerID仍可浏览的项目，空结果为非nil切片。
	PhotoEditProjects(ctx context.Context, ownerID string) ([]domain.PhotoEditProject, error)
	// PhotoEditVersions 在ctx下返回ownerID/assetID的完整历史，按创建时间和UUID排序。
	PhotoEditVersions(ctx context.Context, ownerID, assetID string) ([]domain.PhotoEditVersion, error)
	// PhotoEditVersion 在ctx下查询精确ownerID/assetID/id；不存在返回ErrNotFound，不搜索其他用户。
	PhotoEditVersion(ctx context.Context, ownerID, assetID, id string) (domain.PhotoEditVersion, error)
	// CreatePhotoEditVersion 在ctx下插入已授权input，忽略其中State/时间，由原数据库默认值生成。
	CreatePhotoEditVersion(ctx context.Context, input domain.PhotoEditVersion) (domain.PhotoEditVersion, error)
	// SetPhotoEditVersionState 在ctx下更新已经授权的id为原pending/ready/failed状态，返回持久行。
	SetPhotoEditVersionState(ctx context.Context, id, state string) (domain.PhotoEditVersion, error)
	// CommitPhotoEditVersion 在ctx下记录已经成功入库及叠放的id的at时间；不替代媒体提交过程。
	CommitPhotoEditVersion(ctx context.Context, id string, at time.Time) (domain.PhotoEditVersion, error)
}

// PhotoEditFiles 只读取已授权工作台版本的固定文件；不选原片、不启动分析或创建目录。
type PhotoEditFiles interface {
	// Report 在ctx下解析ownerID/id已有report.json，返回按原Schema剔除未知字段的JSON；损坏或缺失返回内部错误。
	Report(ctx context.Context, ownerID, id string) (json.RawMessage, error)
	// File 在ctx下打开ownerID/id的固定name，返回必须由调用者关闭的流；不存在或非文件返回ErrNotFound。
	File(ctx context.Context, ownerID, id, name string) (io.ReadSeekCloser, domain.MediaFileStat, error)
}

// PhotoEditModel 在API生命周期内调用专用模型，不读取图库或持久化报告；调用者负责串行任务调度。
type PhotoEditModel interface {
	// Plan 在ctx取消/超时下终止input的建议生成；summary只接收公开摘要，可为nil。
	Plan(ctx context.Context, input domain.PhotoEditAnalysisInput, summary func(string)) (domain.PhotoEditPlanResult, error)
	// Review 在ctx下评价input的有序版本图像，返回剔除未知字段的原评价Schema JSON。
	Review(ctx context.Context, input domain.PhotoEditAnalysisInput, summary func(string)) (json.RawMessage, error)
}

// PhotoEditAnalysis 执行单个已入队版本的完整准备、分析、渲染和保存，不写版本状态或图库。
type PhotoEditAnalysis interface {
	// AnalyzePhotoEdit 在API拥有的ctx下处理actor/row；progress接收固定阶段和公开摘要增量。
	AnalyzePhotoEdit(ctx context.Context, actor domain.Actor, row domain.PhotoEditVersion, progress func(stage, delta string)) error
}

// PhotoEditOriginal 只读选择本人原片或非编辑预览，必要时在专用HOME转换临时模型输入。
type PhotoEditOriginal interface {
	// PhotoEditOriginal 在ctx下选择actor/asset的真实输入；release只回收本次转换文件，调用方必须调用。
	PhotoEditOriginal(ctx context.Context, actor domain.Actor, asset domain.AssetDetail) (source, path string, release func(), err error)
}

// PhotoEditWorkspace 管理独立工作台的写入和真实图像解码；不负责身份、版本索引或模型排队。
type PhotoEditWorkspace interface {
	// ValidateRoot 在ctx下检查实际工作台目录与protected媒体/导入路径双向分离；路径不存在时按原绝对路径判断。
	ValidateRoot(ctx context.Context, protected []string) error
	// InspectImage 在ctx下解析上传的原始input字节，返回实际格式/页数/编码；不创建版本目录。
	InspectImage(ctx context.Context, input []byte) (domain.PhotoEditImageInfo, error)
	// SaveUpload 在ctx下为已授权ownerID/id保存固定extension原字节和预览；失败仅移除本次新版本目录。
	SaveUpload(ctx context.Context, ownerID, id, extension string, input []byte) error
	// Measure 在ctx下读取已授权ownerID/id/name的真实图像，返回与原Sharp一致的五项统计。
	Measure(ctx context.Context, ownerID, id, name string) (domain.PhotoEditHistogram, error)
	// SaveRender 在ctx下按adjustments从本版本original-input.jpg生成image.jpg/annotation.png；不覆盖原片或删除既有版本。
	SaveRender(ctx context.Context, ownerID, id string, adjustments domain.PhotoEditRender) error
	// SavePreview 在ctx下将已授权source只读图像保存为本版original-input.jpg或preview.jpg，目录限制在工作台。
	SavePreview(ctx context.Context, ownerID, id, name, source string) error
	// ImagePath 在ctx下确认已授权ownerID/id固定JPEG输入存在，供原生模型读取；不对外返回此路径。
	ImagePath(ctx context.Context, ownerID, id, name string) (string, error)
	// SaveReport 在ctx下保存已验证report的原Markdown/JSON，不写版本状态或图库。
	SaveReport(ctx context.Context, ownerID, id string, report domain.PhotoEditAnalysisReport) error
}

// PhotoEditCommitStore 保留固定资产ID、元数据交接及原有叠放的事务边界，不执行文件或队列操作。
type PhotoEditCommitStore interface {
	// CreatePhotoEditMedia 在ctx下为ownerID/versionID创建input的hidden资产、EXIF和queued账本；唯一内容冲突返回ErrMediaDuplicate。
	CreatePhotoEditMedia(ctx context.Context, ownerID, versionID string, input domain.MediaCreate) error
	// EnsurePhotoEditExif 在ctx下补齐已经授权的id的字节数，用于建档后进程中断的恢复。
	EnsurePhotoEditExif(ctx context.Context, id string, size int64) error
	// AddPhotoEditUsage 在ctx下按原AssetCreate顺序为ownerID增加bytes，恢复既有资产不得重复调用。
	AddPhotoEditUsage(ctx context.Context, ownerID string, bytes int64) error
	// RollbackPhotoEditMedia 只删除ctx下本次ownerID/id/path精确行，保持原异步文件回收责任。
	RollbackPhotoEditMedia(ctx context.Context, ownerID, id, path string) error
	// AppendPhotoEditStack 在ctx下持原raw-pair锁加入originalID/editedID，返回叠放ID及是否实际变更。
	AppendPhotoEditStack(ctx context.Context, ownerID, originalID, editedID string) (string, bool, error)
}

// PhotoEditCommitEvents 仅发送原叠放变更用户通知，不广播资产或工作台私有路径。
type PhotoEditCommitEvents interface {
	// PhotoEditStackChanged 在ctx下通知ownerID重新读取叠放；已提交重放不重复通知。
	PhotoEditStackChanged(ctx context.Context, ownerID string) error
}

// PhotoEditRecoveryTasks 复用原元数据账本，在恢复hidden资产时记录真实重新入队，不标记虚假完成。
type PhotoEditRecoveryTasks interface {
	// QueueAssetTasks 为ctx下已授权ids记录task，force保留原队列去重/代次规则。
	QueueAssetTasks(ctx context.Context, ids []string, task string, force bool) error
}
