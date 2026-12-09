package domain

import "encoding/json"

// SyncReadQuery 仅标识冻结原同步查询；适配器使用生成的固定switch，不能将请求文本作为SQL执行。
type SyncReadQuery string

// SyncReadOptions 保存原用户/窗口/回填范围；AfterID用于下一页或原ACK，BeforeID和OriginID只用于明确的回填/创建边界。
// AfterTieID仅在同一次读取跨页时携带关联键；客户端ACK不能设置它，初始ACK仍跳过同一updateId全部关联。
type SyncReadOptions struct {
	UserID, NowID, BeforeID, OriginID string
	AfterID                           *string
	AfterTieID                        *string
}

// SyncProjection 保存sqlc类型化行经固定字段白名单投影后的原协议JSON，不接受任意数据库模型或用户提交对象。
type SyncProjection struct{ JSON json.RawMessage }

// syncData 将受控同步投影限定为本包载荷，由HTTP层选择确切序列化分支。
func (SyncProjection) syncData() {}

// SyncProjectionRow 将原排序游标与协议字段分离；回填起点和成员查询保留原createId/用户字段供用例编排。
type SyncProjectionRow struct {
	Cursor string
	// TieID是同一updateId下的稳定关联排序键，不编码进JSON或客户端ACK。
	TieID string
	Data  SyncProjection
}
