package domain

// ContentInventorySource 固定扫描页中的资产版本与实际原片；包含回收站、离线及旧备份版本。
// Checksum 是逻辑完整文件 SHA-1，不能用外部库路径摘要代替。UpdateID 用于提交前的并发检查。
type ContentInventorySource struct {
	ID, UserID, UpdateID, Path string
	Filesystem                 string
	Checksum, Recovery         []byte
	Offline                    bool
	// InitialChecksum 仅用于没有完整文件摘要的普通外部库资产，稳定读取建立初始基线，不能用于旧恢复版本。
	InitialChecksum bool
}

// ContentInventoryRecord 记录本次稳定读取结果；Failure 非空时不得携带成功证据。
// Signature 是实际源 inode 状态；持久化还需包含源路径及资产 UpdateID，不据此自动开启门禁。
type ContentInventoryRecord struct {
	Source             ContentInventorySource
	Evidence           ContentEvidence
	Signature, Failure string
	Filesystem         string
}
