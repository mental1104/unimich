package domain

import "encoding/json"

// FutoImmichIntegration 保留原表中的配置 JSON，不丢失历史扩展字段或显式 null。
type FutoImmichIntegration struct {
	ID            string          `json:"id"`
	ScheduleID    string          `json:"scheduleId"`
	Configuration json.RawMessage `json:"configuration"`
}

// FutoImmichLibrary 只公开备份所需的外部库字段，不泄漏所有者与统计信息。
type FutoImmichLibrary struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	ImportPaths       []string `json:"importPaths"`
	ExclusionPatterns []string `json:"exclusionPatterns"`
}

// FutoImmichState 按原 StorageFolder 顺序提供实际媒体根目录与有效外部库。
type FutoImmichState struct {
	DataPath    string              `json:"dataPath"`
	DataFolders []string            `json:"dataFolders"`
	Libraries   []FutoImmichLibrary `json:"libraries"`
}

// FutoIntegrationsConfig 缺失的集成必须省略，不投影为 null 或虚构默认配置。
type FutoIntegrationsConfig struct {
	ImmichState       *FutoImmichState       `json:"immichState,omitempty"`
	ImmichIntegration *FutoImmichIntegration `json:"immichIntegration,omitempty"`
}

// FutoDatabaseDumpUpdate 区分未提供的字段；完整配置验证仍由原系统配置用例负责。
type FutoDatabaseDumpUpdate struct {
	Enabled        *bool
	KeepLastAmount *float64
}

// FutoIntegrationUpdate 保存配置 DTO 的原字段；nil 分别表示 paused/repositoryId/retentionPolicy 未提供。
// RepositoryID 仍是原任意字符串，交由原 UUID 数据库查询处理，不新增客户端参数门禁。
type FutoIntegrationUpdate struct {
	Name                string
	Worm                bool
	Cron                string
	DataFolders         []string
	BackupConfiguration bool
	Libraries           []string
	RetentionPolicy     json.RawMessage
	Paused              *bool
	RepositoryID        *string
}
