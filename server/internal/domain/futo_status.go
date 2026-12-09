package domain

import "encoding/json"

// FutoScheduleStatus 是原计划的公开投影，空日期按原 undefined 省略，仓库数组按计划 ordering 排序。
type FutoScheduleStatus struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Paused       bool     `json:"paused"`
	Cron         string   `json:"cron"`
	LastRun      *string  `json:"lastRun,omitempty"`
	LastFinished *string  `json:"lastFinished,omitempty"`
	Repositories []string `json:"repositories"`
}

// FutoJobStatus 只输出原公开字段，data、sequence 和日志路径不进入响应。
type FutoJobStatus struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	RepositoryID string           `json:"repositoryId"`
	Status       string           `json:"status"`
	QueuedAt     string           `json:"queuedAt"`
	Start        *string          `json:"start,omitempty"`
	End          *string          `json:"end,omitempty"`
	Progress     *FutoJobProgress `json:"progress,omitempty"`
	Outcome      json.RawMessage  `json:"outcome,omitempty"`
}

// FutoDumpStatus 是主应用实际数据库备份设置，不复制整份含其他配置的管理对象。
type FutoDumpStatus struct {
	Enabled        bool    `json:"enabled"`
	KeepLastAmount float64 `json:"keepLastAmount"`
}

// FutoIntegrationStatus 保留未配置时仅返回工具可用性，以及已配置时的字段缺失/null 规则。
type FutoIntegrationStatus struct {
	Integration     *FutoImmichIntegration `json:"integration,omitempty"`
	Repository      json.RawMessage        `json:"repository,omitempty"`
	Backend         *FutoBackend           `json:"backend,omitempty"`
	Schedule        *FutoScheduleStatus    `json:"schedule,omitempty"`
	LatestBackupJob *FutoJobStatus         `json:"latestBackupJob,omitempty"`
	DatabaseDump    *FutoDumpStatus        `json:"databaseDump,omitempty"`
	WarningIgnored  *bool                  `json:"databaseDumpWarningIgnored,omitempty"`
	WarningEnabled  *bool                  `json:"databaseDumpWarningEnabled,omitempty"`
	ResticAvailable bool                   `json:"resticAvailable"`
}
