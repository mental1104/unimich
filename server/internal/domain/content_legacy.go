package domain

import (
	"bytes"
	"crypto/sha256"
	"regexp"
	"strings"
)

// 只用于判断是否需要重新读文件。设备号仅在同一次打开期间检查，不能作为跨挂载的内容身份。
var contentFileStat = regexp.MustCompile(`^[0-9]+:[0-9]+:[0-9]+:-?[0-9]+:-?[0-9]+$`)

// ContentFileHint 去除临时挂载设备号，保留用于发现文件变动的字段。
func ContentFileHint(signature string) string {
	if !contentFileStat.MatchString(signature) {
		return ""
	}
	_, hint, _ := strings.Cut(signature, ":")
	return hint
}

// MatchesFile 核对完整逻辑原片，不能以去除元数据后的图像主体指纹代替。
func (e ContentEvidence) MatchesFile(other ContentEvidence) bool {
	return len(e.FileSHA256) == sha256.Size && bytes.Equal(e.FileSHA256, other.FileSHA256) && len(e.FileSHA1) == 20 && bytes.Equal(e.FileSHA1, other.FileSHA1)
}

// LegacyContentEvidence 是尚未迁入不可变存储的内部证据；每次上传必须验证实际源签名后才能判定覆盖完整。
type LegacyContentEvidence struct {
	Managed     bool
	HasRecovery bool
	Source      ContentInventorySource
	Evidence    ContentEvidence
	Signature   string
}
