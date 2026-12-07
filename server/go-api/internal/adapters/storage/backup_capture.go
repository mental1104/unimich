package storage

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

// backupNS 保留Node BigInt纳秒语义，避免远期mtime以UnixNano转换时溢出。
func backupNS(seconds, nanoseconds int64) string {
	var result big.Int
	result.Mul(big.NewInt(seconds), big.NewInt(1_000_000_000))
	result.Add(&result, big.NewInt(nanoseconds))
	return result.String()
}

// backupSignature 从实际info生成原dev:ino:size:mtimeNs:ctimeNs签名；无法取得底层Linux状态即拒绝。
func backupSignature(info os.FileInfo) (string, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("File identity unavailable")
	}
	return fmt.Sprintf("%d:%d:%d:%s:%s", stat.Dev, stat.Ino, info.Size(), backupNS(stat.Mtim.Sec, stat.Mtim.Nsec), backupNS(stat.Ctim.Sec, stat.Ctim.Nsec)), nil
}

// backupStablePath 要求path为规范绝对普通文件且没有任意层级符号链接，返回实际inode签名。
func backupStablePath(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !info.Mode().IsRegular() || actual != path {
		return "", errors.New("Unsafe published upload path")
	}
	return backupSignature(info)
}

// backupReadEvidence 在ctx下流式校验path的SHA-1及前后inode状态；只有最多64MiB的候选图像保留完整缓冲区。
func backupReadEvidence(ctx context.Context, path string) (checksum []byte, data []byte, signature string, err error) {
	signature, err = backupStablePath(path)
	if err != nil {
		return
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return
	}
	opened, err := backupSignature(before)
	if err != nil {
		return
	}
	if opened != signature {
		err = errors.New("Published upload changed")
		return
	}
	hash := sha1.New()
	buffer := make([]byte, 1024*1024)
	var total int64
	candidate := false
	for {
		if err = ctx.Err(); err != nil {
			return
		}
		n, readErr := file.Read(buffer)
		if n > 0 {
			part := buffer[:n]
			if total == 0 {
				candidate = domain.BackupSnapshotCandidate(part) && before.Size() <= 64*1024*1024
				if candidate {
					data = make([]byte, 0, int(before.Size()))
				}
			}
			_, _ = hash.Write(part)
			if candidate {
				data = append(data, part...)
			}
			total += int64(n)
			if total > before.Size() {
				err = errors.New("Published upload grew during capture")
				return
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			err = readErr
			return
		}
	}
	after, err := file.Stat()
	if err != nil {
		return
	}
	afterSignature, err := backupSignature(after)
	if err != nil {
		return
	}
	current, err := backupStablePath(path)
	if err != nil {
		return
	}
	if total != before.Size() || afterSignature != signature || current != signature {
		err = errors.New("Published upload changed during capture")
		return
	}
	checksum = hash.Sum(nil)
	return
}

// backupPrivateDirectory 校验path真实目录的私有权限，不创建或修复管理员提供的目录。
func backupPrivateDirectory(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("Unsafe backup snapshot directory")
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if actual != path {
		return errors.New("Unsafe backup snapshot directory")
	}
	if !info.IsDir() || info.Mode().Perm()&077 != 0 {
		return errors.New("Backup snapshot directory must be private")
	}
	return nil
}

// backupValidateSnapshot 重新核对root内id/checksum.format布局、0600文件和完整摘要，不依赖当前NAS源。
func backupValidateSnapshot(ctx context.Context, root, id, path string, checksum []byte) ([]byte, string, error) {
	if err := backupPrivateDirectory(root); err != nil {
		return nil, "", err
	}
	directory := filepath.Join(root, id)
	if err := backupPrivateDirectory(directory); err != nil {
		return nil, "", err
	}
	if filepath.Dir(path) != directory {
		return nil, "", errors.New("Unsafe backup snapshot path")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 64*1024*1024 {
		return nil, "", errors.New("Unsafe backup snapshot file")
	}
	actual, data, signature, err := backupReadEvidence(ctx, path)
	if err != nil {
		return nil, "", err
	}
	if !bytes.Equal(actual, checksum) {
		return nil, "", errors.New("Backup snapshot checksum or stability mismatch")
	}
	format, supported := domain.BackupSnapshotFormat(data)
	if !supported || filepath.Base(path) != hex.EncodeToString(checksum)+"."+format {
		return nil, "", errors.New("Backup snapshot image format mismatch")
	}
	return data, signature, nil
}

// CaptureBackupUpload 在ctx下固定新发布input的稳定原貌；未知格式仍记录来源，不猜测恢复配方或改写源文件。
func (s *MediaFiles) CaptureBackupUpload(ctx context.Context, target domain.BackupUploadTarget, id string, input domain.MediaCreate) (capture domain.BackupUploadCapture, err error) {
	checksum, data, signature, err := backupReadEvidence(ctx, input.File.Path)
	if err != nil {
		return capture, err
	}
	if !bytes.Equal(checksum, input.File.Hash) {
		return capture, errors.New("Published upload checksum mismatch")
	}
	if data != nil {
		root := target.SnapshotRoot
		if root == "" || !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return capture, errors.New("Private upload snapshot root is required")
		}
		for _, path := range target.ImportPaths {
			if backupWithin(path, root) || backupWithin(root, path) {
				return capture, errors.New("Private upload snapshot root is required")
			}
		}
		if !regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`).MatchString(id) {
			return capture, errors.New("Invalid backup snapshot identity")
		}
		if err = backupPrivateDirectory(root); err != nil {
			return capture, err
		}
		rootHandle, err := os.OpenRoot(root)
		if err != nil {
			return capture, err
		}
		defer rootHandle.Close()
		if err = rootHandle.Mkdir(id, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return capture, err
		}
		// 固化新目录条目，防止崩溃后数据库保留快照引用而父目录尚未落盘。
		parent, err := os.Open(root)
		if err != nil {
			return capture, err
		}
		err = errors.Join(parent.Sync(), parent.Close())
		if err != nil {
			return capture, err
		}
		directory := filepath.Join(root, id)
		if err = backupPrivateDirectory(directory); err != nil {
			return capture, err
		}
		var retained []byte
		for _, format := range []string{"jpg", "png", "heic"} {
			path := filepath.Join(directory, hex.EncodeToString(checksum)+"."+format)
			retained, capture.SnapshotSignature, err = backupValidateSnapshot(ctx, root, id, path, checksum)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return capture, err
			}
			capture.SnapshotPath = path
			break
		}
		if capture.SnapshotPath == "" {
			format, supported := domain.BackupSnapshotFormat(data)
			if supported {
				handle, err := os.OpenRoot(directory)
				if err != nil {
					return capture, err
				}
				defer handle.Close()
				name := hex.EncodeToString(checksum) + "." + format
				err = copyExclusiveBackup(ctx, handle, bytes.NewReader(data), name, 0600)
				if err != nil && !errors.Is(err, os.ErrExist) {
					return capture, err
				}
				syncDirectory, err := os.Open(directory)
				if err != nil {
					return capture, err
				}
				err = syncDirectory.Sync()
				_ = syncDirectory.Close()
				if err != nil {
					return capture, err
				}
				capture.SnapshotPath = filepath.Join(directory, name)
				retained, capture.SnapshotSignature, err = backupValidateSnapshot(ctx, root, id, capture.SnapshotPath, checksum)
				if err != nil {
					return capture, err
				}
				sourceInfo, err := os.Stat(input.File.Path)
				if err != nil {
					return capture, err
				}
				snapshotInfo, err := os.Stat(capture.SnapshotPath)
				if err != nil {
					return capture, err
				}
				if os.SameFile(sourceInfo, snapshotInfo) {
					return capture, errors.New("Backup snapshot cannot share the source inode")
				}
			}
		}
		if capture.SnapshotPath != "" {
			capture.Recovery, _ = domain.CreateBackupSelfRecovery(retained)
		}
	}
	current, err := backupStablePath(input.File.Path)
	if err != nil {
		return capture, err
	}
	if current != signature {
		return capture, errors.New("Upload changed before capture")
	}
	return capture, nil
}
