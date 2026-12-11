package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// RemoteInventoryFiles 保留NAS文件身份核验，只把字节流计算交给受信远端。
// 每个批次持有独立computer，所有批次共享reads限制磁盘读取；不提供本地计算回落。
type RemoteInventoryFiles struct {
	local    *ContentFiles
	computer ports.ContentComputer
	reads    chan struct{}
}

// NewRemoteInventoryFiles 借用local、批次独占computer及全局reads信号量；调用方负责关闭computer。
func NewRemoteInventoryFiles(local *ContentFiles, computer ports.ContentComputer, reads chan struct{}) *RemoteInventoryFiles {
	return &RemoteInventoryFiles{local: local, computer: computer, reads: reads}
}

// InventorySignature 在ctx下沿用NAS本地inode签名，不采纳Mac或SMB侧文件身份。
func (s *RemoteInventoryFiles) InventorySignature(ctx context.Context, source domain.ContentInventorySource) (string, error) {
	return s.local.InventorySignature(ctx, source)
}

// InspectInventory 在NAS固定source句柄，远端计算后再次核对源与已有摘要。
// 传输故障返回error供队列有界重试；文件失败写Failure，绝不误报覆盖或自行封存。
func (s *RemoteInventoryFiles) InspectInventory(ctx context.Context, source domain.ContentInventorySource) (domain.ContentInventoryRecord, error) {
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
	// 读取名额限制NAS并行I/O，已读完的小图像可在Mac解析时与下一份传输重叠。
	select {
	case s.reads <- struct{}{}:
	case <-ctx.Done():
		return result, ctx.Err()
	}
	var once sync.Once
	release := func() { once.Do(func() { <-s.reads }) }
	defer release()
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

	info, err := file.Stat()
	if err != nil {
		result.Failure = "source-unreadable"
		return result, nil
	}
	if info.Size() <= 0 {
		result.Failure = "fingerprint-failed"
		return result, nil
	}
	input := &inventoryTransferReader{reader: &contentCopyReader{ctx: ctx, reader: file}, remaining: info.Size(), release: release}
	evidence, failure, err := s.computer.InspectContent(ctx, input, info.Size(), source.Recovery)
	if err != nil {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if err = checkStableContent(file, source.Path, signature); err != nil {
		result.Failure = "source-changed"
		return result, nil
	}
	if failure != "" {
		if failure != "fingerprint-failed" {
			return result, errors.New("Invalid remote inventory failure")
		}
		result.Failure = failure
		return result, nil
	}
	if input.remaining != 0 || evidence.Version != domain.ContentFingerprintVersion || len(evidence.FileSHA1) != 20 || len(evidence.FileSHA256) != 32 || evidence.Size <= 0 || evidence.Fingerprint == "" || (evidence.Kind != "whole-file" && evidence.Kind != "image-body") {
		return result, errors.New("Incomplete remote inventory evidence")
	}
	if len(source.Recovery) == 0 && evidence.Size != info.Size() {
		return result, errors.New("Remote inventory size mismatch")
	}
	if !initial && !bytes.Equal(source.Checksum, evidence.FileSHA1) {
		result.Failure = "checksum-mismatch"
		return result, nil
	}
	result.Evidence, result.Signature = evidence, signature
	return result, nil
}

// inventoryTransferReader 在原片最后一个字节读出后归还读取名额，剩余计算不占磁盘槽。
type inventoryTransferReader struct {
	reader    io.Reader
	remaining int64
	release   func()
}

// Read 把借用buffer交给底层流并更新剩余字节；短读由传输层判为失败，release幂等。
func (r *inventoryTransferReader) Read(buffer []byte) (int, error) {
	n, err := r.reader.Read(buffer)
	r.remaining -= int64(n)
	if r.remaining <= 0 {
		r.release()
	}
	return n, err
}
