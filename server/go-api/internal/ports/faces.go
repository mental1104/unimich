package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FaceStore 访问原手工/识别面孔及编辑投影；ctx 取消须终止查询，所有写入保留既有数据库触发器。
type FaceStore interface {
	// FacesForPersonAsset 在 ctx 下按原 person/asset 组合读取未删除面孔，包含不可见行及 viewer 的本地人物版本。
	FacesForPersonAsset(ctx context.Context, viewerID, assetID, groupID string) ([]domain.Face, error)
	// FaceOwner 检查 viewer 对 id 对应未删除资产的所有权，不应用锁定/PIN 或管理员绕过。
	FaceOwner(ctx context.Context, viewerID, id string) (bool, error)
	// Faces 按原 X1 顺序加载 assetID 的未删除可见面孔及 viewer 自己的人物版本。
	Faces(ctx context.Context, viewerID, assetID string) ([]domain.Face, error)
	// Face 读取 id 的未删除记录和 viewer 人物版本，缺失为 ErrNotFound。
	Face(ctx context.Context, viewerID, id string) (domain.Face, error)
	// FaceFrame 加载 assetID 的真实 EXIF、派生尺寸和编辑，不制造默认 EXIF 行。
	FaceFrame(ctx context.Context, assetID string) (domain.FaceFrame, error)
	// CreateFace 为 assetID/groupID 写入 box 的手工框，资产归属状态由原 BEFORE INSERT 触发器填充。
	CreateFace(ctx context.Context, assetID, groupID string, box domain.FaceBox) error
	// ReassignFace 将 id 指向 groupID，不修改原框、资产或原片。
	ReassignFace(ctx context.Context, id, groupID string) error
	// FirstPersonFace 返回 groupID 的第一个未删除可见面孔，不重写原无 ORDER BY 语义。
	FirstPersonFace(ctx context.Context, groupID string) (string, error)
	// DeleteFace 对 id 执行软删或 force 真正删除，特征面孔引用与审计由原 FK/trigger 维护。
	DeleteFace(ctx context.Context, id string, force bool) error
}
