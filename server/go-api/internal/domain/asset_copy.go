package domain

// AssetCopyState 是原复制流程读取的稳定前状态；SidecarPath 仅选择未编辑的 sidecar 文件。
type AssetCopyState struct {
	ID, Type, OriginalPath string
	StackID, SidecarPath   *string
	Favorite               bool
}

// AssetCopyRequest 保存显式 UUID 和五项复制开关，默认 true 由协议边界按原 DTO 规则设置。
type AssetCopyRequest struct {
	SourceID, TargetID                            string
	Albums, SharedLinks, Stack, Favorite, Sidecar bool
}
