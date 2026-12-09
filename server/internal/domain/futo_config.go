package domain

// FutoBandwidth 是原备份带宽设置；QuietHours 未提供时不输出，零速率表示不限速。
type FutoBandwidth struct {
	BytesPerSec float64 `json:"bytesPerSec"`
	QuietHours  *string `json:"quietHours,omitempty"`
}

// FutoPlacement 表示原仓库的站点/存储集群；两个 nil 表示全局放置。
type FutoPlacement struct {
	SiteCode           *string `json:"siteCode"`
	StorageClusterCode *string `json:"storageClusterCode"`
}

// FutoConnectionPlacement 按原优先级同时提供自动值、最终值和来源。
type FutoConnectionPlacement struct {
	FutoPlacement
	Automatic float64 `json:"automatic"`
	Effective float64 `json:"effective"`
	Source    string  `json:"source"`
}

// FutoConnections 保留安装现有的显式 override，自动值没有人为套用 override 的上限。
type FutoConnections struct {
	Override   *int                      `json:"override"`
	Placements []FutoConnectionPlacement `json:"placements"`
	Min        int                       `json:"min"`
	Max        int                       `json:"max"`
}

// FutoConfig 是配置端点的公开投影，不暴露同表中的加密密钥、会话秘密或账号凭据。
type FutoConfig struct {
	Bandwidth   FutoBandwidth   `json:"bandwidth"`
	Connections FutoConnections `json:"connections"`
}

// FutoConfigUpdate 区分不修改连接数与显式 null（删除 override），带宽更新替换整个设置。
type FutoConfigUpdate struct {
	Bandwidth          *FutoBandwidth
	ConnectionsPresent bool
	Connections        *int
}
