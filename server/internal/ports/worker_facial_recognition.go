package ports

import (
	"context"
	"iter"
	"time"
)

// WorkerFacialRecognitionPolicy 是原ML/人脸开关、距离及核心数量的配置投影；MinFaces 保留数值以便在原搜索边界验证。
type WorkerFacialRecognitionPolicy struct {
	Enabled               bool
	MaxDistance, MinFaces float64
}

// WorkerFacialRecognitionConfig 保留批量刷新与单脸缓存读取，不维护第二份配置。
type WorkerFacialRecognitionConfig interface {
	WorkerFacialRecognitionPolicy(context.Context, bool) (WorkerFacialRecognitionPolicy, error)
}

// WorkerRecognitionAsset 是原关联用户后的资产快照，日期参与人物出生日期约束。
type WorkerRecognitionAsset struct {
	OwnerID, ClusterGroupID, Visibility string
	FileCreatedAt                       time.Time
}

// WorkerRecognitionFace 是原未软删除脸快照；nil Asset/Embedding 仍进入原 failed 分支。
type WorkerRecognitionFace struct {
	ID, SourceType           string
	PersonGroupID, Embedding *string
	Asset                    *WorkerRecognitionAsset
}

// WorkerRecognitionMatch 保留数据库距离次序，只读取归属，不在Go重算距离。
type WorkerRecognitionMatch struct {
	ID            string
	PersonGroupID *string
}

// WorkerRecognitionSearch 保留原单独搜索事务的全部约束，HasPerson 用于第二次回退搜索。
type WorkerRecognitionSearch struct {
	ClusterGroupID, Embedding string
	NumResults, MaxDistance   float64
	HasPerson                 bool
	MinBirthDate              time.Time
}

// WorkerFacialRecognitionStore 保留900锁、流、独立提交、向量事务与原状态字符串比较所需字段。
type WorkerFacialRecognitionStore interface {
	WithWorkerFacialRecognitionLock(context.Context, func() error) error
	RecordWorkerRecognition(context.Context, string, string) error
	WorkerRecognitionFace(context.Context, string) (*WorkerRecognitionFace, error)
	WorkerRecognitionFaces(context.Context, bool, string) iter.Seq2[string, error]
	WorkerRecognitionLastRun(context.Context) (*string, error)
	WorkerRecognitionLatestFaceDate(context.Context) (*string, error)
	SetWorkerRecognitionLastRun(context.Context, string) error
	UnassignWorkerRecognitionFaces(context.Context, string) error
	VacuumWorkerFacialRecognition(context.Context) error
	PrewarmWorkerRecognitionFaces(context.Context) error
	SearchWorkerRecognitionFaces(context.Context, WorkerRecognitionSearch) ([]WorkerRecognitionMatch, error)
	CreateWorkerRecognitionGroup(context.Context, string) (string, error)
	WorkerRecognitionPersonExists(context.Context, string, string) (bool, error)
	CreateWorkerRecognitionPerson(context.Context, string, string, string) error
	AssignWorkerRecognitionFace(context.Context, string, string) error
}

// WorkerFacialRecognitionJobs 保留等待活动上游、等待数量、单次defer与缩略图优先级，不清空队列。
type WorkerFacialRecognitionJobs interface {
	WaitWorkerRecognitionUpstream(context.Context) error
	WaitingWorkerRecognitionJobs(context.Context) (int64, error)
	QueueWorkerRecognitionBatch(context.Context, []string) error
	DeferWorkerRecognitionFace(context.Context, string) error
	QueueWorkerRecognitionThumbnail(context.Context, string, string) error
}
