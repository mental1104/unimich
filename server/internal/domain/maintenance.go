package domain

// MaintenanceAction 是原维护 DTO；可选文件名和回滚 ID 不改变既有协议命名。
type MaintenanceAction struct {
	Action                string  `json:"action"`
	RestoreBackupFilename *string `json:"restoreBackupFilename,omitempty"`
	RollbackRepositoryID  *string `json:"rollbackRepositoryId,omitempty"`
	RollbackSnapshotID    *string `json:"rollbackSnapshotId,omitempty"`
}

// MaintenanceState 保存原 system_metadata 记录；Secret 仅用于 JWT，禁止进入 HTTP 状态或日志。
type MaintenanceState struct {
	Active bool               `json:"isMaintenanceMode"`
	Secret string             `json:"secret,omitempty"`
	Action *MaintenanceAction `json:"action,omitempty"`
}

// MaintenanceStatus 是维护模式公开/私有状态，公开副本必须隐藏具体错误。
type MaintenanceStatus struct {
	Active           bool     `json:"active"`
	Action           string   `json:"action"`
	Progress         *float64 `json:"progress,omitempty"`
	Task             string   `json:"task,omitempty"`
	Error            string   `json:"error,omitempty"`
	FutoBackupsJobID string   `json:"futoBackupsJobId,omitempty"`
}

// InstallFolder 是原磁盘探测结果，Files 排除 .immich 标记，包含普通文件和子目录。
type InstallFolder struct {
	Folder   string `json:"folder"`
	Readable bool   `json:"readable"`
	Writable bool   `json:"writable"`
	Files    int    `json:"files"`
}
