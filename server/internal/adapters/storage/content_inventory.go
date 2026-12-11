package storage

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/mental1104/immich/server/internal/domain"
)

// InventorySignature 只检查 source 的常规文件身份，不读取照片正文；ctx 取消或离线均失败。
// 返回值只用于核对已完成的指纹证据，不能替代首次计算完整文件摘要。
func (s *ContentFiles) InventorySignature(ctx context.Context, source domain.ContentInventorySource) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if source.Offline {
		return "", errors.New("Inventory source offline")
	}
	file, signature, err := openStableContent(source.Path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return signature, checkStableContent(file, source.Path, signature)
}

// InspectInventory 对已由服务端资产查询选出的 source 稳定读取；旧恢复版本按逻辑原片而非代表文件计算。
// 已离线、缺少完整文件身份、摘要变化或不支持的图像均返回明确失败记录，不误报已覆盖。
func (s *ContentFiles) InspectInventory(ctx context.Context, source domain.ContentInventorySource) (domain.ContentInventoryRecord, error) {
	result := domain.ContentInventoryRecord{Source: source}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if source.Offline {
		result.Failure = "offline"
		return result, nil
	}
	initial := source.InitialChecksum && len(source.Checksum) == 0 && len(source.Recovery) == 0
	if len(source.Checksum) != 20 && !initial {
		result.Failure = "missing-file-checksum"
		return result, nil
	}
	file, signature, err := openStableContent(source.Path)
	if err != nil {
		result.Failure = "source-unreadable"
		return result, nil
	}
	defer file.Close()
	result.Filesystem, err = contentFilesystem(file)
	if err != nil {
		return result, err
	}

	var evidence domain.ContentEvidence
	if len(source.Recovery) == 0 {
		evidence, err = domain.InspectContentStream(ctx, file)
	} else {
		// 原恢复配方上限为 64 MiB；超限不尝试截断后生成可信指纹。
		var data []byte
		data, err = io.ReadAll(io.LimitReader(file, 64*1024*1024+1))
		if err == nil {
			var restored []byte
			restored, err = domain.RestoreBackupImage(data, source.Recovery)
			if err == nil {
				evidence, err = domain.InspectContent(restored)
			}
		}
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err != nil {
		result.Failure = "fingerprint-failed"
		return result, nil
	}
	if err = checkStableContent(file, source.Path, signature); err != nil {
		result.Failure = "source-changed"
		return result, nil
	}
	if !initial && !bytes.Equal(evidence.FileSHA1, source.Checksum) {
		result.Failure = "checksum-mismatch"
		return result, nil
	}
	if evidence.Version != domain.ContentFingerprintVersion {
		return result, errors.New("Unexpected content fingerprint policy")
	}
	result.Evidence, result.Signature = evidence, signature
	return result, nil
}
