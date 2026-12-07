package domain

// UploadCheckItem 保留客户端不透明 id 和原始校验字符串；协议允许任意字符串，不强加 SHA1 长度限制。
type UploadCheckItem struct{ ID, Checksum string }

// UploadMatch 是原查询返回的真实账号内指纹，包含回收站状态，顺序决定重复指纹最后一项优先。
type UploadMatch struct {
	ID       string
	Checksum []byte
	Trashed  bool
}

// UploadCheckResult 保留原接受/重复 DTO；可选字段只在拒绝项返回，false 回收状态不能省略。
type UploadCheckResult struct {
	ID        string `json:"id"`
	Action    string `json:"action"`
	Reason    string `json:"reason,omitempty"`
	AssetID   string `json:"assetId,omitempty"`
	IsTrashed *bool  `json:"isTrashed,omitempty"`
}

// AssetTaskRequest 是已校验的批量任务名与资产 ID 列表；重复 ID 保留给原非 metadata 作业语义。
type AssetTaskRequest struct {
	Name     string
	AssetIDs []string
}

// AssetTaskPayload 保存原 worker 的实际任务负载，metadata 的 force/type 不与默认值混淆。
type AssetTaskPayload struct {
	ID        string `json:"id"`
	Force     *bool  `json:"force,omitempty"`
	AssetType string `json:"assetType,omitempty"`
}
