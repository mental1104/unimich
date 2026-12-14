package domain

// PendingCorrection 仅接受已保存的目标规则和单张资产，客户端不能传入实际目标路径。
type PendingCorrection struct {
	AssetID string `json:"assetId"`
	Action  string `json:"action"`
	Confirm string `json:"confirm,omitempty"`
}

type PendingPlan struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Proof   string `json:"proof"`
	Applied bool   `json:"applied"`
}
