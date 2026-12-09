package domain

// LegacyContentEvidence 是尚未迁入不可变存储的内部证据；每次上传必须验证实际源签名后才能判定覆盖完整。
type LegacyContentEvidence struct {
	Managed     bool
	HasRecovery bool
	Source      ContentInventorySource
	Evidence    ContentEvidence
	Signature   string
}
