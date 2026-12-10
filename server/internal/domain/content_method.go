package domain

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
)

// ContentFingerprintMethod 与数据库 kind 的枚举值相同；完整方法身份是 fingerprintVersion + kind。
// 已落盘值不可重命名或改变含义，新算法必须使用新版本并显式迁移。
type ContentFingerprintMethod string

const (
	// ContentWholeFileV1 保留全部字节，指纹为完整 SHA-256；不应用图像恢复配方。
	ContentWholeFileV1 ContentFingerprintMethod = "whole-file"
	// ContentImageBodyV1 使用冻结的格式分段规则和受保护结构摘要，并要求完整文件可无损恢复。
	ContentImageBodyV1 ContentFingerprintMethod = "image-body"
)

// Method 校验 e 中落盘的方法和版本；未知值返回错误，不能自动猜测其他算法。
func (e ContentEvidence) Method() (ContentFingerprintMethod, error) {
	method := ContentFingerprintMethod(e.Kind)
	if e.Version != ContentFingerprintVersion || (method != ContentWholeFileV1 && method != ContentImageBodyV1) {
		return "", errors.New("Unsupported content fingerprint method")
	}
	return method, nil
}

// WithRecordedIdentity 在完整 SHA-256 已由调用方查到同一文件后，固定已有 kind/format/fingerprint。
// 整文件历史身份不能自动升级成本体；本体身份出现算法漂移则失败，禁止覆盖既有口径。
func (e ContentEvidence) WithRecordedIdentity(kind, format, fingerprint string) (ContentEvidence, error) {
	recorded := ContentEvidence{Version: e.Version, Kind: kind}
	method, err := recorded.Method()
	if err != nil {
		return ContentEvidence{}, err
	}
	if method == ContentWholeFileV1 {
		if len(e.FileSHA256) != sha256.Size || format != "binary" || fingerprint != hex.EncodeToString(e.FileSHA256) {
			return ContentEvidence{}, errors.New("Invalid recorded whole-file identity")
		}
		e.Kind, e.Format, e.Fingerprint, e.Recovery = kind, format, fingerprint, nil
		return e, nil
	}
	if e.Kind != kind || e.Format != format || e.Fingerprint != fingerprint {
		return ContentEvidence{}, errors.New("Recorded content fingerprint method changed")
	}
	return e, nil
}

// InspectContentStreamForMethod 按已落盘 method 检查 reader 的完整字节；ctx 控制取消。
// whole-file 永远直接计算整文件摘要，不能因解析器后来支持该格式而改变历史版本的身份。
func InspectContentStreamForMethod(ctx context.Context, reader io.Reader, method ContentFingerprintMethod) (ContentEvidence, error) {
	if method == ContentImageBodyV1 {
		e, err := InspectContentStream(ctx, reader)
		if err != nil {
			return ContentEvidence{}, err
		}
		if e.Kind != string(method) {
			return ContentEvidence{}, errors.New("Recorded image-body method unavailable")
		}
		return e, nil
	}
	if method != ContentWholeFileV1 {
		return ContentEvidence{}, errors.New("Unsupported content fingerprint method")
	}
	one, two := sha1.New(), sha256.New()
	size, err := io.Copy(io.MultiWriter(one, two), &contentContextReader{ctx: ctx, reader: reader})
	if err != nil {
		return ContentEvidence{}, err
	}
	if size == 0 {
		return ContentEvidence{}, errors.New("Empty content")
	}
	return ContentEvidence{Version: ContentFingerprintVersion, Kind: string(method), Format: "binary", Fingerprint: hex.EncodeToString(two.Sum(nil)), FileSHA1: one.Sum(nil), FileSHA256: two.Sum(nil), Size: size}, nil
}

// inspectContentForMethod 为内存 data 沿用记录方法，返回独立摘要；不修改输入字节。
func inspectContentForMethod(data []byte, method ContentFingerprintMethod) (ContentEvidence, error) {
	return InspectContentStreamForMethod(context.Background(), bytes.NewReader(data), method)
}
