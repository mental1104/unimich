package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// WorkerIphoneReferenceServiceFiles 仅提供引用安全事务所需精确文件操作；无递归媒体删除或任意覆盖入口。
type WorkerIphoneReferenceServiceFiles struct{}

// workerReferenceSourceID 保留原snapshot工具的小写UUID布局，不把版本号策略额外加到历史身份。
var workerReferenceSourceID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

// workerReferenceChecksum 保留原完整SHA1小写键，不能把图像本体指纹误作文件身份。
var workerReferenceChecksum = regexp.MustCompile(`^[a-f0-9]{40}$`)

// RealWorkerIphoneReferencePath 返回实际canonical路径，任何fs错误原样传播，不创建或修复目录。
func (WorkerIphoneReferenceServiceFiles) RealWorkerIphoneReferencePath(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(actual)
}

// workerReferenceSignature 是原BigInt stat签名，沿用已验证纳秒实现，不丢远期时间精度。
func workerReferenceSignature(info os.FileInfo) (string, error) { return backupSignature(info) }

// workerReferenceCanonical 核实完整路径没有符号链接别名；不将路径清洗后当作已验证原路径。
func workerReferenceCanonical(path, message string) error {
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	actual, err = filepath.Abs(actual)
	if err != nil {
		return err
	}
	if actual != path {
		return errors.New(message)
	}
	return nil
}

// ReadPreparedWorkerIphoneReference 按锁外证据有界重读64MiB，核对fd/path两份纳秒签名及完整SHA1，不在发布锁内调用ExifTool。
func (WorkerIphoneReferenceServiceFiles) ReadPreparedWorkerIphoneReference(ctx context.Context, path, signature, checksum string) (contentResult []byte, err error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, file.Close())
		if err != nil {
			contentResult = nil
		}
	}()
	before, err := file.Stat()
	if err != nil {
		return nil, err
	}
	actual, err := workerReferenceSignature(before)
	if err != nil {
		return nil, err
	}
	changed := func() error { return errors.New("Backup bytes changed before reference commit") }
	if !before.Mode().IsRegular() || before.Size() > 64*1024*1024 || actual != signature {
		return nil, changed()
	}
	if err = workerReferenceCanonical(path, "Backup bytes changed before reference commit"); err != nil {
		return nil, err
	}
	content := make([]byte, int(before.Size()))
	if _, err = io.ReadFull(workerLibraryReader{ctx, file}, content); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, changed()
		}
		return nil, err
	}
	extra := make([]byte, 1)
	n, readErr := file.Read(extra)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, readErr
	}
	after, err := file.Stat()
	if err != nil {
		return nil, err
	}
	opened, err := workerReferenceSignature(after)
	if err != nil {
		return nil, err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	named, err := workerReferenceSignature(current)
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum(content)
	if n > 0 || opened != signature || named != signature {
		return nil, changed()
	}
	if err = workerReferenceCanonical(path, "Backup bytes changed before reference commit"); err != nil {
		return nil, err
	}
	if hex.EncodeToString(sum[:]) != checksum {
		return nil, changed()
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return content, nil
}

// WorkerIphoneReferenceSignature 拒绝非规范普通文件、链接和超过原64MiB限制的暂存版本。
func (WorkerIphoneReferenceServiceFiles) WorkerIphoneReferenceSignature(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	stat, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !stat.Mode().IsRegular() || stat.Size() > 64*1024*1024 {
		return "", errors.New("Unsafe staged backup file")
	}
	if err = workerReferenceCanonical(path, "Unsafe staged backup file"); err != nil {
		return "", err
	}
	return workerReferenceSignature(stat)
}

// WorkerIphoneReferenceSignatureOrAbsent 只有真实ENOENT可重入；逐级验证已有父目录，悬空目录链接不能伪装成缺失。
func (s WorkerIphoneReferenceServiceFiles) WorkerIphoneReferenceSignatureOrAbsent(ctx context.Context, path string) (*string, error) {
	signature, err := s.WorkerIphoneReferenceSignature(ctx, path)
	if err == nil {
		return &signature, nil
	}
	if !errors.Is(err, syscall.ENOENT) {
		return nil, err
	}
	for parent := filepath.Dir(path); ; parent = filepath.Dir(parent) {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		stat, e := os.Lstat(parent)
		if e == nil {
			if !stat.IsDir() {
				return nil, errors.New("Unsafe staged backup file")
			}
			if e = workerReferenceCanonical(parent, "Unsafe staged backup file"); e != nil {
				return nil, e
			}
			return nil, nil
		}
		if !errors.Is(e, syscall.ENOENT) || parent == filepath.Dir(parent) {
			return nil, e
		}
	}
}

// SyncWorkerIphoneReferenceDirectory 通过无跟随目录fd同步精确目录项，删除或发布失败不伪造持久成功。
func (WorkerIphoneReferenceServiceFiles) SyncWorkerIphoneReferenceDirectory(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

// UnlinkWorkerIphoneReference 只移除业务刚完成完整证据校验的单一路径，不提供递归或force选项。
func (WorkerIphoneReferenceServiceFiles) UnlinkWorkerIphoneReference(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return syscall.Unlink(path)
}

// workerReferenceStableSnapshot 只读完整0600 pin或自有临时副本，核对前后fd/path签名和摘要。
func workerReferenceStableSnapshot(ctx context.Context, path, checksum string) (contentResult []byte, signatureResult string, err error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, "", err
	}
	defer func() {
		err = errors.Join(err, file.Close())
		if err != nil {
			contentResult = nil
			signatureResult = ""
		}
	}()
	before, err := file.Stat()
	if err != nil {
		return nil, "", err
	}
	if !before.Mode().IsRegular() || before.Size() > 64*1024*1024 || before.Mode().Perm() != 0600 {
		return nil, "", errors.New("Unsafe backup snapshot file")
	}
	signature, err := workerReferenceSignature(before)
	if err != nil {
		return nil, "", err
	}
	// stable 每次同时检查路径与fd；不能只因打开句柄仍存在就忽略原路径已被替换。
	stable := func() error {
		current, e := os.Lstat(path)
		if e != nil {
			return e
		}
		actual, e := workerReferenceSignature(current)
		if e != nil {
			return e
		}
		if !current.Mode().IsRegular() || actual != signature {
			return errors.New("Backup snapshot source changed")
		}
		return workerReferenceCanonical(path, "Backup snapshot source changed")
	}
	if err = stable(); err != nil {
		return nil, "", err
	}
	content, err := io.ReadAll(io.LimitReader(workerLibraryReader{ctx, file}, 64*1024*1024+1))
	if err != nil {
		return nil, "", err
	}
	after, err := file.Stat()
	if err != nil {
		return nil, "", err
	}
	if err = stable(); err != nil {
		return nil, "", err
	}
	actual, err := workerReferenceSignature(after)
	if err != nil {
		return nil, "", err
	}
	sum := sha1.Sum(content)
	if actual != signature || int64(len(content)) != after.Size() || hex.EncodeToString(sum[:]) != checksum {
		return nil, "", errors.New("Backup snapshot checksum or stability mismatch")
	}
	return content, signature, nil
}

// workerReferenceValidatedSnapshot 验证私有根、两段身份布局、实际格式和完整内容；不要求当前NAS原片存在。
func workerReferenceValidatedSnapshot(ctx context.Context, root, path, checksum string) ([]byte, string, error) {
	if !workerReferenceChecksum.MatchString(checksum) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, "", errors.New("Invalid backup snapshot identity")
	}
	if err := backupPrivateDirectory(root); err != nil {
		return nil, "", err
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return nil, "", err
	}
	parts := strings.Split(relative, string(filepath.Separator))
	if len(parts) != 2 || !workerReferenceSourceID.MatchString(parts[0]) || (parts[1] != checksum+".jpg" && parts[1] != checksum+".png" && parts[1] != checksum+".heic") {
		return nil, "", errors.New("Unsafe backup snapshot path")
	}
	if err = backupPrivateDirectory(filepath.Dir(path)); err != nil {
		return nil, "", err
	}
	content, signature, err := workerReferenceStableSnapshot(ctx, path, checksum)
	if err != nil {
		return nil, "", err
	}
	format, supported := domain.BackupSnapshotFormat(content)
	if !supported {
		return nil, "", errors.New("Unsupported backup snapshot image")
	}
	if filepath.Base(path) != checksum+"."+format {
		return nil, "", errors.New("Backup snapshot image format mismatch")
	}
	return content, signature, nil
}

// ReadWorkerIphoneReferenceSnapshot 只依赖精确已保留pin，源文件变化或离线不能让先前手机版本失效。
func (WorkerIphoneReferenceServiceFiles) ReadWorkerIphoneReferenceSnapshot(ctx context.Context, root, path, checksum string) ([]byte, error) {
	data, _, err := workerReferenceValidatedSnapshot(ctx, root, path, checksum)
	return data, err
}

// CreateWorkerIphoneReferenceSnapshot 先独立复核已有pin，再考虑只读NAS源；新副本COW失败退回复制，以自有副本无覆盖发布。
func (s WorkerIphoneReferenceServiceFiles) CreateWorkerIphoneReferenceSnapshot(ctx context.Context, root, sourcePath, sourceID, checksum string) (result ports.WorkerIphoneReferenceSnapshot, err error) {
	if !workerReferenceSourceID.MatchString(sourceID) || !workerReferenceChecksum.MatchString(checksum) {
		return result, errors.New("Invalid backup snapshot identity")
	}
	if err = backupPrivateDirectory(root); err != nil {
		return result, err
	}
	directory := filepath.Join(root, sourceID)
	if err = os.Mkdir(directory, 0700); err == nil {
		err = s.SyncWorkerIphoneReferenceDirectory(ctx, root)
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return result, err
	}
	if err = backupPrivateDirectory(directory); err != nil {
		return result, err
	}
	for _, suffix := range []string{"jpg", "png", "heic"} {
		path := filepath.Join(directory, checksum+"."+suffix)
		data, signature, e := workerReferenceValidatedSnapshot(ctx, root, path, checksum)
		if e == nil {
			return ports.WorkerIphoneReferenceSnapshot{Path: path, Checksum: checksum, Signature: signature, Bytes: int64(len(data))}, nil
		}
		if !errors.Is(e, syscall.ENOENT) {
			return result, e
		}
	}
	if !filepath.IsAbs(sourcePath) || filepath.Clean(sourcePath) != sourcePath || backupWithin(root, sourcePath) {
		return result, errors.New("Unsafe backup snapshot source")
	}
	if err = workerReferenceCanonical(sourcePath, "Unsafe backup snapshot source"); err != nil {
		return result, err
	}
	source, err := os.OpenFile(sourcePath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, source.Close()) }()
	before, err := source.Stat()
	if err != nil {
		return result, err
	}
	if !before.Mode().IsRegular() || before.Size() > 64*1024*1024 {
		return result, errors.New("Unsafe backup snapshot source")
	}
	signature, err := workerReferenceSignature(before)
	if err != nil {
		return result, err
	}
	// sourceStable 在完整复制与最终发布后核实原源签名，不把同名替换误认为原图未变。
	sourceStable := func() error {
		named, e := os.Lstat(sourcePath)
		if e != nil {
			return e
		}
		namedSig, e := workerReferenceSignature(named)
		if e != nil {
			return e
		}
		opened, e := source.Stat()
		if e != nil {
			return e
		}
		openedSig, e := workerReferenceSignature(opened)
		if e != nil {
			return e
		}
		if !named.Mode().IsRegular() || namedSig != signature || openedSig != signature {
			return errors.New("Backup snapshot source changed")
		}
		return workerReferenceCanonical(sourcePath, "Backup snapshot source changed")
	}
	if err = sourceStable(); err != nil {
		return result, err
	}
	temporaryDirectory, err := os.MkdirTemp(directory, ".snapshot-")
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(temporaryDirectory)) }()
	temporary := filepath.Join(temporaryDirectory, "retained")
	copied, err := os.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return result, err
	}
	cloneErr := unix.IoctlFileClone(int(copied.Fd()), int(source.Fd()))
	if cloneErr != nil {
		if err = copied.Truncate(0); err == nil {
			_, err = source.Seek(0, io.SeekStart)
		}
		if err == nil {
			_, err = io.Copy(copied, io.LimitReader(workerLibraryReader{ctx, source}, 64*1024*1024+1))
		}
	}
	if err == nil {
		err = copied.Chmod(0600)
	}
	if err == nil {
		err = copied.Sync()
	}
	err = errors.Join(err, copied.Close())
	if err != nil {
		return result, err
	}
	retained, _, err := workerReferenceStableSnapshot(ctx, temporary, checksum)
	if err != nil {
		return result, err
	}
	retainedInfo, err := os.Lstat(temporary)
	if err != nil {
		return result, err
	}
	if os.SameFile(before, retainedInfo) {
		return result, errors.New("Backup snapshot cannot share the source inode")
	}
	if err = sourceStable(); err != nil {
		return result, err
	}
	if err = backupPrivateDirectory(root); err != nil {
		return result, err
	}
	if err = backupPrivateDirectory(directory); err != nil {
		return result, err
	}
	format, supported := domain.BackupSnapshotFormat(retained)
	if !supported {
		return result, errors.New("Unsupported backup snapshot image")
	}
	final := filepath.Join(directory, checksum+"."+format)
	if err = os.Link(temporary, final); err != nil && !errors.Is(err, os.ErrExist) {
		return result, err
	}
	if err = syscall.Unlink(temporary); err != nil {
		return result, err
	}
	if err = s.SyncWorkerIphoneReferenceDirectory(ctx, directory); err != nil {
		return result, err
	}
	published, finalSignature, err := workerReferenceValidatedSnapshot(ctx, root, final, checksum)
	if err != nil {
		return result, err
	}
	if err = sourceStable(); err != nil {
		return result, err
	}
	return ports.WorkerIphoneReferenceSnapshot{Path: final, Checksum: checksum, Signature: finalSignature, Bytes: int64(len(published))}, nil
}

// workerReferenceVerifyUpload 在撤销引用之前完整校验新恢复或已有暂存文件，不接受等字节符号链接。
func (s WorkerIphoneReferenceServiceFiles) workerReferenceVerifyUpload(ctx context.Context, path string, expected []byte) (string, error) {
	before, err := s.WorkerIphoneReferenceSignature(ctx, path)
	if err != nil {
		return "", err
	}
	sum := sha1.Sum(expected)
	content, err := s.ReadPreparedWorkerIphoneReference(ctx, path, before, hex.EncodeToString(sum[:]))
	if err != nil {
		return "", err
	}
	after, err := s.WorkerIphoneReferenceSignature(ctx, path)
	if err != nil {
		return "", err
	}
	if !bytes.Equal(content, expected) || before != after {
		return "", errors.New("Restored upload changed before commit")
	}
	return before, nil
}

// RestoreWorkerIphoneReferenceUpload 逐级创建并验证规范目录，以独占临时文件和link(no-clobber)发布；已有文件必须逐字节相同。
func (s WorkerIphoneReferenceServiceFiles) RestoreWorkerIphoneReferenceUpload(ctx context.Context, root, path string, content []byte) (string, error) {
	parent := root
	relative, err := filepath.Rel(parent, filepath.Dir(path))
	if err != nil {
		return "", err
	}
	for _, folder := range strings.Split(relative, string(filepath.Separator)) {
		if folder == "" || folder == "." {
			continue
		}
		next := filepath.Join(parent, folder)
		if err = os.Mkdir(next, 0777); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		stat, e := os.Lstat(next)
		if e != nil {
			return "", e
		}
		if !stat.IsDir() {
			return "", errors.New("Unsafe backup restore directory")
		}
		if e = workerReferenceCanonical(next, "Unsafe backup restore directory"); e != nil {
			return "", e
		}
		if !backupWithin(root, next) {
			return "", errors.New("Unsafe backup restore directory")
		}
		parent = next
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return "", err
	}
	random[6] = (random[6] & 15) | 64
	random[8] = (random[8] & 63) | 128
	token := fmt.Sprintf("%x-%x-%x-%x-%x", random[0:4], random[4:6], random[6:8], random[8:10], random[10:16])
	temporary := path + ".restore-" + token + ".tmp"
	file, err := os.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer syscall.Unlink(temporary)
	_, err = file.Write(content)
	if err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = os.Link(temporary, path); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
		if _, err = s.workerReferenceVerifyUpload(ctx, path, content); err != nil {
			return "", err
		}
	}
	if err = syscall.Unlink(temporary); err != nil {
		return "", err
	}
	if err = s.SyncWorkerIphoneReferenceDirectory(ctx, parent); err != nil {
		return "", err
	}
	return s.workerReferenceVerifyUpload(ctx, path, content)
}

// ReadWorkerIphoneReferenceFallback 仅为旧引用无pin时读取已登记NAS源；最多取原恢复上限再加一字节供恢复器明确拒绝超限。
func (WorkerIphoneReferenceServiceFiles) ReadWorkerIphoneReferenceFallback(ctx context.Context, path string) (contentResult []byte, err error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, file.Close())
		if err != nil {
			contentResult = nil
		}
	}()
	return io.ReadAll(io.LimitReader(workerLibraryReader{ctx, file}, 64*1024*1024+1))
}

// workerReferenceServiceFilesContract 固定纯snapshot共享能力，后续source-refresh无需依赖上传业务或本服务事务。
var _ ports.WorkerIphoneReferenceServiceFiles = WorkerIphoneReferenceServiceFiles{}
