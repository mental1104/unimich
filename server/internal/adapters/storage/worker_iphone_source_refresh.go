package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerIphoneSourceRefreshFiles 复用不可变pin读写，仅新增可信历史目录下wx创建的原始上传恢复版本。
type WorkerIphoneSourceRefreshFiles struct {
	WorkerIphoneReferenceServiceFiles
}

// ReadPreparedWorkerIphoneSource 按锁外图像证据在发布事务内有界复读，不再次等待ExifTool。
func (s WorkerIphoneSourceRefreshFiles) ReadPreparedWorkerIphoneSource(ctx context.Context, path string, image ports.WorkerIphoneReferenceImage) ([]byte, error) {
	data, err := s.ReadPreparedWorkerIphoneReference(ctx, path, image.Signature, image.Checksum)
	if err != nil && err.Error() == "Backup bytes changed before reference commit" {
		return nil, errors.New("Backup source changed before refresh")
	}
	return data, err
}

// WorkerIphoneSourceSignature 在ctx下确认非符号链接普通文件与canonical路径，返回原纳秒签名。
func (WorkerIphoneSourceRefreshFiles) WorkerIphoneSourceSignature(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("Unsafe backup refresh source")
	}
	if err = workerReferenceCanonical(path, "Unsafe backup refresh source"); err != nil {
		return "", err
	}
	return workerReferenceSignature(info)
}

// CreateWorkerIphoneSourceVersion 仅在已验证历史根创建0700目录及0600随机新文件，同步正文与父目录后返回id/path。
// ctx取消或任一步失败只清除本次新文件，不覆盖原片、既有历史版本或pin。
func (WorkerIphoneSourceRefreshFiles) CreateWorkerIphoneSourceVersion(ctx context.Context, root string, content []byte) (id, path string, err error) {
	if err = ctx.Err(); err != nil {
		return "", "", err
	}
	directory := filepath.Join(root, ".fork-origin-versions")
	if err = os.MkdirAll(directory, 0700); err != nil {
		return "", "", err
	}
	if err = workerReferenceCanonical(directory, "Unsafe original upload recovery directory"); err != nil {
		return "", "", err
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return "", "", err
	}
	random[6] = (random[6] & 15) | 64
	random[8] = (random[8] & 63) | 128
	id = fmt.Sprintf("%x-%x-%x-%x-%x", random[:4], random[4:6], random[6:8], random[8:10], random[10:])
	path = filepath.Join(directory, id+"."+domain.BackupImageExtension(content))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", "", err
	}
	keep := false
	defer func() {
		if !keep {
			err = errors.Join(err, os.Remove(path))
			id, path = "", ""
		}
	}()
	_, writeErr := io.Copy(file, workerLibraryReader{ctx, bytes.NewReader(content)})
	if writeErr == nil {
		writeErr = file.Sync()
	}
	err = errors.Join(writeErr, file.Close())
	if err != nil {
		return "", path, err
	}
	parent, err := os.Open(directory)
	if err != nil {
		return "", path, err
	}
	err = errors.Join(parent.Sync(), parent.Close())
	if err != nil {
		return "", path, err
	}
	if err = ctx.Err(); err != nil {
		return "", path, err
	}
	keep = true
	return id, path, nil
}

// UnlinkWorkerIphoneSourceVersion 仅由本次创建记录提供path，删除单个回滚文件，不递归清理目录。
func (WorkerIphoneSourceRefreshFiles) UnlinkWorkerIphoneSourceVersion(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Remove(path)
}

var _ ports.WorkerIphoneSourceRefreshFiles = WorkerIphoneSourceRefreshFiles{}
