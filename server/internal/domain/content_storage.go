package domain

import "time"

// ContentBinding 是本次请求已验证的内部内容引用，不从 HTTP 输入读取。
type ContentBinding struct {
	Reused bool
	// PhotoOnly 只由临时照片门禁设置；提交时独立复核照片覆盖，不冒充全库已封存。
	MediaType  string
	PhotoOnly  bool
	Generation int64
	Object     ContentObject
	Evidence   ContentEvidence
	// Legacy 由稳定存量查询填写；原子建立旧受管资产引用后才回收旧副本。
	Legacy *LegacyContentEvidence
}

// ContentPathVersion 为已鉴权逻辑路径提供完整版本，ModifiedAt 保留上传时间而非内容对象的发布时间。
type ContentPathVersion struct {
	Binding    ContentBinding
	ModifiedAt time.Time
}

// ContentObject 是服务端独立拥有的不可变代表文件，不隶属于任何用户，路径不进入客户端协议。
// Fingerprint 为规则版本下的候选键；复用前仍需验证目标版本可完整恢复。
type ContentObject struct {
	ID, Path, State string
	Evidence        ContentEvidence
}

// ContentVersionCommit 描述已验证文件版本的原子切换；ExpectedRevision 为零表示资产尚无全局版本。
// UserID 必须来自鉴权上下文；Evidence 必须由服务端实际读取生成，不能直接信任客户端指纹。
type ContentVersionCommit struct {
	AssetID, UserID, ContentID string
	ExpectedRevision           int64
	Evidence                   ContentEvidence
}
