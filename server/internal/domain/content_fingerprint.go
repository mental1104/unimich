package domain

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
)

// ContentFingerprintVersion 固定本体解析规则；规则变化必须使用新版本，不能复用旧索引。
const ContentFingerprintVersion = 1

// ContentEvidence 是一次稳定文件读取的内容证据，不代表用户权限或上传已经完成。
// FileSHA1 保留原 API 文件身份；FileSHA256 校验原文件，Fingerprint 只用于全局候选匹配。
// Recovery 为当前完整文件的无损配方；whole-file 模式没有配方，不尝试剥离未知格式。
type ContentEvidence struct {
	Version                   int
	Kind, Format, Fingerprint string
	FileSHA1, FileSHA256      []byte
	Size                      int64
	Recovery                  []byte
}

// InspectContent 为只读 data 生成完整摘要与版本化本体指纹，不重新编码或修改源文件。
// 未识别、超过图像大小限制或恢复配方容量超限的输入按整文件判重；不丢弃任何源字节。
// HEIF 缺解码配置只在其余结构完整时退化为整文件；其他结构解析失败仍返回错误。
func InspectContent(data []byte) (ContentEvidence, error) {
	shaOne, shaTwo := sha1.Sum(data), sha256.Sum256(data)
	evidence := ContentEvidence{Version: ContentFingerprintVersion, Kind: "whole-file", Format: "binary", Fingerprint: hex.EncodeToString(shaTwo[:]), FileSHA1: shaOne[:], FileSHA256: shaTwo[:], Size: int64(len(data))}
	wholeFile := evidence
	if len(data) == 0 {
		return ContentEvidence{}, errors.New("Empty content")
	}
	if !BackupSnapshotCandidate(data) || len(data) > backupImageLimit {
		return evidence, nil
	}
	var pieces []backupImagePiece
	var descriptor string
	var err error
	if isBackupHEIF(data) {
		pieces, descriptor, err = inspectBackupHEIF(data)
		evidence.Format = "HEIC"
	} else {
		pieces, err = backupRasterPieces(data)
		evidence.Format = "JPEG"
		if BackupImageExtension(data) == "png" {
			evidence.Format = "PNG"
		}
	}
	if errors.Is(err, errHEIFMissingConfiguration) {
		// 不把缺配置子图像排除出身份，也不生成无法验证的本体恢复配方。
		return wholeFile, nil
	}
	if err != nil {
		return ContentEvidence{}, err
	}
	core := sha256.New()
	for _, piece := range pieces {
		if !piece.metadata {
			_, _ = core.Write(piece.data)
		}
	}
	// JPEG 原恢复配方把所有 APP 段独立保存；候选指纹额外保护非 EXIF/XMP/COM 段，
	// 防止 ICC、Adobe、辅助图或未知扩展变化被当成同一显示内容。
	protected := sha256.New()
	if evidence.Format == "JPEG" {
		for _, piece := range pieces {
			if piece.metadata && !editableJPEGMetadata(piece.data) {
				_, _ = protected.Write(piece.data)
			}
		}
	}
	evidence.Fingerprint = hex.EncodeToString(core.Sum(nil)) + ":" + hex.EncodeToString(protected.Sum(nil))
	if descriptor != "" {
		evidence.Fingerprint += ":" + descriptor
	}
	evidence.Kind = "image-body"
	evidence.Recovery, err = CreateBackupSelfRecovery(data)
	if errors.Is(err, errBackupRecoveryTooLarge) {
		// 超限是恢复资料的容量限制，不是原片读取失败。保留完整字节身份和原片，
		// 不放宽旧配方协议，也不让无法无损恢复的元数据版本共享图像本体。
		return wholeFile, nil
	}
	if err != nil {
		return ContentEvidence{}, err
	}
	return evidence, nil
}

// editableJPEGMetadata 只把独立片段 segment 中已识别的 EXIF/XMP 和 COM 排除出本体身份。
// 参数来自已验证的 JPEG 分段器；未知 APP 段保守参与指纹，不丢失显示或多图语义。
func editableJPEGMetadata(segment []byte) bool {
	if len(segment) < 4 || segment[0] != 0xff {
		return false
	}
	offset := 1
	for offset < len(segment) && segment[offset] == 0xff {
		offset++
	}
	if offset+3 > len(segment) {
		return false
	}
	marker := segment[offset]
	if marker == 0xfe {
		return true
	}
	if marker != 0xe1 {
		return false
	}
	length := int(binary.BigEndian.Uint16(segment[offset+1:]))
	if length < 2 || offset+1+length != len(segment) {
		return false
	}
	payload := segment[offset+3:]
	return bytes.HasPrefix(payload, []byte("Exif\x00\x00")) || bytes.HasPrefix(payload, []byte("http://ns.adobe.com/xap/1.0/\x00")) || bytes.HasPrefix(payload, []byte("http://ns.adobe.com/xmp/extension/\x00"))
}

// VerifyContentVersion 用候选 source 和目标版本 evidence 复原完整原文件，并验证 SHA-256。
// 仅对相同版本化本体候选调用；结果为新缓冲区。失败禁止建立引用或删除上传暂存文件。
func VerifyContentVersion(source []byte, evidence ContentEvidence) ([]byte, error) {
	if evidence.Version != ContentFingerprintVersion || len(evidence.FileSHA256) != sha256.Size || len(evidence.FileSHA1) != sha1.Size {
		return nil, errors.New("Invalid content evidence")
	}
	method, err := evidence.Method()
	if err != nil {
		return nil, err
	}
	actual, err := inspectContentForMethod(source, method)
	if err != nil {
		return nil, err
	}
	if actual.Kind != evidence.Kind || actual.Format != evidence.Format || actual.Fingerprint != evidence.Fingerprint {
		return nil, errors.New("Content body identity mismatch")
	}
	var output []byte
	switch evidence.Kind {
	case "whole-file":
		output = bytes.Clone(source)
	case "image-body":
		output, err = RestoreBackupImage(source, evidence.Recovery)
	default:
		return nil, errors.New("Unsupported content evidence")
	}
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(output)
	originalDigest := sha1.Sum(output)
	if int64(len(output)) != evidence.Size || !bytes.Equal(digest[:], evidence.FileSHA256) || !bytes.Equal(originalDigest[:], evidence.FileSHA1) {
		return nil, errors.New("Content version verification failed")
	}
	return output, nil
}
