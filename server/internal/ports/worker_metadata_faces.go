package ports

import (
	"context"
	"encoding/json"
)

// WorkerMetadataExistingFace 是原metadata资产快照的身份/来源，不在导入时重新筛选ML脸或软删状态。
type WorkerMetadataExistingFace struct{ ID, SourceType string }

// WorkerMetadataFaceAsset 保留导入人物所需的四项原快照字段，原片内容和文件路径不由此分支读取。
type WorkerMetadataFaceAsset struct {
	ID, OwnerID, ClusterGroupID string
	Faces                       []WorkerMetadataExistingFace
}

// WorkerMetadataPersonName 是原带隐藏人物的distinct lower(name)查询结果，匹配时仍使用JS默认小写规则。
type WorkerMetadataPersonName struct{ PersonGroupID, Name string }

// WorkerMetadataMissingPerson 是本轮新组及人物版本；重复未知名字仍保留原逐区域创建行为。
type WorkerMetadataMissingPerson struct{ PersonGroupID, OwnerID, ClusterGroupID, Name string }

// WorkerMetadataImportedFace 是原EXIF插入行；数值以PG驱动文本投影编码，保留NaN/Infinity的数据库错误。
// ImageWidth/Height与边框字段为合法JSON标量或null，不把缺失值提前补为零。
type WorkerMetadataImportedFace struct {
	ID, AssetID, PersonGroupID                                                          string
	ImageWidth, ImageHeight, BoundingBoxX1, BoundingBoxY1, BoundingBoxX2, BoundingBoxY2 json.RawMessage
}

// WorkerMetadataPersonFace 保存最后一次批量upsert所需的owner/group/face，不覆盖原人物的其他属性。
type WorkerMetadataPersonFace struct{ OwnerID, PersonGroupID, FaceAssetID string }

// WorkerMetadataFaceStore 保留原组/人物/脸/引用分别提交的顺序，所有ctx取消或SQL错误向调用者传播。
type WorkerMetadataFaceStore interface {
	WorkerMetadataPersonNames(context.Context, string) ([]WorkerMetadataPersonName, error)
	CreateWorkerMetadataGroups(context.Context, []WorkerMetadataMissingPerson) error
	CreateWorkerMetadataPeople(context.Context, []WorkerMetadataMissingPerson) error
	RefreshWorkerMetadataFaces(context.Context, []WorkerMetadataImportedFace, []string) error
	UpdateWorkerMetadataPersonFaces(context.Context, []WorkerMetadataPersonFace) error
}
