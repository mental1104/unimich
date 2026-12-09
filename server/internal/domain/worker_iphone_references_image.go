package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
)

// CreateWorkerIphoneReferenceRecovery 复用原严格分段生成phone配方，再用source实际恢复完整原字节证明等价。
// 两个输入均只读且有64MiB上限；不把相同视觉或相同ExifTool摘要当成字节恢复证明。
func CreateWorkerIphoneReferenceRecovery(phone, source []byte) ([]byte, error) {
	if len(phone) > backupImageLimit || len(source) > backupImageLimit {
		return nil, errors.New("Oversized backup recovery input")
	}
	recipe, err := CreateBackupSelfRecovery(phone)
	if err != nil {
		return nil, err
	}
	restored, err := RestoreBackupImage(source, recipe)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(restored, phone) {
		return nil, errors.New("Recovery image data differs")
	}
	return recipe, nil
}

// WorkerIphoneReferenceEncodedFingerprint 返回原JPEG编码/显示配置或PNG/HEIC严格编码指纹后缀。
// ExifTool图像摘要由读取器另行加入，二者缺一不可；不重编码，不忽略未知编码结构。
func WorkerIphoneReferenceEncodedFingerprint(data []byte) (string, error) {
	if len(data) > backupImageLimit {
		return "", errors.New("Oversized backup recovery input")
	}
	if isBackupHEIF(data) {
		_, fingerprint, err := inspectBackupHEIF(data)
		return fingerprint, err
	}
	if bytes.HasPrefix(data, []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		pieces, err := backupRasterPieces(data)
		if err != nil {
			return "", err
		}
		hash := sha256.New()
		for _, piece := range pieces {
			if !piece.metadata {
				hash.Write(piece.data)
			}
		}
		return hex.EncodeToString(hash.Sum(nil)), nil
	}
	if len(data) < 4 || binary.BigEndian.Uint16(data[:2]) != 0xffd8 {
		return "", errors.New("Unsupported backup reference image")
	}
	core, rendering := sha256.New(), sha256.New()
	core.Write(data[:2])
	offset := 2
	for offset < len(data) {
		start := offset
		if data[offset] != 0xff {
			return "", errors.New("Invalid JPEG marker")
		}
		offset++
		for offset < len(data) && data[offset] == 0xff {
			offset++
		}
		if offset >= len(data) {
			return "", errors.New("Truncated JPEG marker")
		}
		marker := data[offset]
		offset++
		if marker == 0xda || marker == 0xd9 {
			core.Write(data[start:])
			return hex.EncodeToString(core.Sum(nil)) + ":" + hex.EncodeToString(rendering.Sum(nil)), nil
		}
		if offset+2 > len(data) {
			return "", errors.New("Truncated JPEG marker")
		}
		length := int(binary.BigEndian.Uint16(data[offset : offset+2]))
		end := offset + length
		if length < 2 || end > len(data) {
			return "", errors.New("Invalid JPEG segment length")
		}
		payload := data[offset+2 : end]
		if marker >= 0xe0 && marker <= 0xef || marker == 0xfe {
			// 原Buffer.toString('ascii')去掉高位，再检查前11字节；不能改成UTF8或字节前缀规则。
			icc := len(payload) >= len("ICC_PROFILE")
			if icc {
				for i, b := range []byte("ICC_PROFILE") {
					if payload[i]&0x7f != b {
						icc = false
						break
					}
				}
			}
			if icc || marker == 0xee {
				rendering.Write(data[start:end])
			}
		} else {
			core.Write(data[start:end])
		}
		offset = end
	}
	return "", errors.New("Missing JPEG scan")
}
