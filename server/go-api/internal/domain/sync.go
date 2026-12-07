package domain

import "time"

// SyncPageSize 限制每批从数据库取出的记录，HTTP 逐条写出后再取下一批，不缓冲完整图库。
const SyncPageSize = 256

// SyncAck 是会话内保存的原始确认；格式不被擅自改写，Type 只决定对应同步实体。
type SyncAck struct{ Type, Ack string }

// SyncRequest 表示已经验证的实体类型列表与显式重置，不允许调用方指定其他用户或会话。
type SyncRequest struct {
	Types []string
	Reset bool
}

// SyncData 限定流式载荷种类，数据库类型和任意内部实体不能直接进入 HTTP。
type SyncData interface{ syncData() }

// SyncEmpty 是完成和重置帧的真实空对象。
type SyncEmpty struct{}

// syncData 将空帧限定为本包声明的同步载荷。
func (SyncEmpty) syncData() {}

// SyncAsset 保存本人资产的公开同步字段及排序游标，不把详情的 owner/tags/任务状态带入同步。
type SyncAsset struct {
	Asset    AssetDetail
	StackID  *string
	UpdateID string
}

// syncData 将资产声明为受控的同步载荷。
func (SyncAsset) syncData() {}

// SyncAssetDelete 保存原审计表记录，只表示已经永久移除的资产，不把软删误写为硬删除。
type SyncAssetDelete struct{ AssetID, UpdateID string }

// syncData 将删除审计声明为受控的同步载荷。
func (SyncAssetDelete) syncData() {}

// SyncEXIF 使用原生日期供同步序列化为 JS Date 形状；详情/搜索的 PostgreSQL JSON 日期文本另行保留。
type SyncEXIF struct {
	AssetID, UpdateID      string
	Value                  AssetEXIF
	OriginalAt, ModifiedAt *time.Time
	ProfileDescription     *string
	FPS                    *float64
}

// syncData 将 EXIF 声明为受控的同步载荷。
func (SyncEXIF) syncData() {}

// SyncUser 保存原公开用户或本人私有资料；AuthUser 帧只能由本人范围查询产生。
type SyncUser struct {
	User     User
	UpdateID string
}

// syncData 将用户声明为受控的同步载荷。
func (SyncUser) syncData() {}

// SyncUserDelete 保存原全局公开用户删除审计，不包含用户凭据或资料。
type SyncUserDelete struct{ UserID, UpdateID string }

// syncData 将用户删除审计声明为受控的同步载荷。
func (SyncUserDelete) syncData() {}

// SyncFrame 是一个带确认标识的语义帧；Type 与 Data 由用例固定组合，HTTP 层负责 JSONL 编码。
type SyncFrame struct {
	Type, Ack string
	Data      SyncData
}
