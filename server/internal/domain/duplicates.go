package domain

// DuplicateMember 保存原裸资产、EXIF 与标签投影及 PG JSON 日期，不自动加载 owner/人物/堆叠。
type DuplicateMember struct {
	Asset                                                                  AssetDetail
	CreatedText, UpdatedText, FileCreatedText, FileModifiedText, LocalText string
	Tags                                                                   []StackTag
}

// DuplicateGroup 保存一个真实重复分组及按本地拍摄日期排序的可见成员。
type DuplicateGroup struct {
	ID      string
	Members []DuplicateMember
}

// DuplicateResolution 保留原输入的顺序和重复项；数组重复项会影响原权限计数语义。
type DuplicateResolution struct {
	ID    string   `json:"duplicateId"`
	Keep  []string `json:"keepAssetIds"`
	Trash []string `json:"trashAssetIds"`
}

// DuplicateResolutionResult 是原逐组结果；业务失败仍由 HTTP 200 返回，权限预检失败则整批拒绝。
type DuplicateResolutionResult struct {
	ID      string `json:"id"`
	Success bool   `json:"success"`
	Error   string `json:"error,omitempty"`
	Message string `json:"errorMessage,omitempty"`
}
