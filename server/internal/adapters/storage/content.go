package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mental1104/immich/server/internal/domain"
)

// ContentFiles 拥有与上传及外部图库隔离的不可变内容目录；目录须由管理员提前配置。
// 发布只创建随机新文件，现有对象永不覆盖；数据库引用与回收许可由上层目录事务负责。
type ContentFiles struct {
	root     *os.Root
	location string
}

// NewContentFiles 打开独立绝对 location，不自动创建挂载点；返回实例由调用方 Close。
func NewContentFiles(location string) (*ContentFiles, error) {
	if !filepath.IsAbs(location) {
		return nil, errors.New("Content root must be absolute")
	}
	root, err := os.OpenRoot(location)
	if err != nil {
		return nil, err
	}
	return &ContentFiles{root: root, location: filepath.Clean(location)}, nil
}

// Close 释放根句柄；调用方必须先等待文件操作结束。
func (s *ContentFiles) Close() error { return s.root.Close() }

// Inspect 稳定读取 source 的完整证据；不接受符号链接、非普通文件或读取中发生的修改。
// 该方法仅供已鉴权的暂存/存量路径，路径授权由媒体适配器或扫描入口负责。
func (s *ContentFiles) Inspect(ctx context.Context, source string) (domain.ContentEvidence, string, error) {
	file, signature, err := openStableContent(source)
	if err != nil {
		return domain.ContentEvidence{}, "", err
	}
	defer file.Close()
	evidence, err := domain.InspectContentStream(ctx, file)
	if err == nil {
		err = checkStableContent(file, source, signature)
	}
	if err != nil {
		return domain.ContentEvidence{}, "", err
	}
	return evidence, signature, nil
}

// CheckLegacySignature 在 ctx 下对已登记 source 核对 inode 签名；任何外部变化都让上传门禁关闭。
func (s *ContentFiles) CheckLegacySignature(ctx context.Context, source domain.LegacyContentEvidence) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if source.Source.Offline {
		return errors.New("Legacy source offline")
	}
	actual, err := backupStablePath(source.Source.Path)
	if err != nil {
		return err
	}
	if hint := domain.ContentFileHint(actual); hint == "" || hint != domain.ContentFileHint(source.Signature) || len(source.Evidence.FileSHA256) != sha256.Size {
		return errors.New("Legacy content source changed")
	}
	return nil
}

// RetireManaged 在旧资产已绑定不可变版本后回收其受管旧副本；绝不删除外部图库路径。
// 先原子移到本目录独占隔离名，再核验完整 SHA-256。意外替换的文件恢复或保留隔离副本，不能猜测后删除。
func (s *ContentFiles) RetireManaged(ctx context.Context, legacy domain.LegacyContentEvidence) error {
	if !legacy.Managed {
		return errors.New("External content cannot be retired")
	}
	media := filepath.Dir(s.location)
	relative, err := filepath.Rel(media, legacy.Source.Path)
	if err != nil || !filepath.IsLocal(relative) || (!strings.HasPrefix(relative, "upload"+string(filepath.Separator)) && !strings.HasPrefix(relative, "library"+string(filepath.Separator))) {
		return errors.New("Legacy path is not managed")
	}
	if err = s.CheckLegacySignature(ctx, legacy); err != nil {
		return err
	}
	quarantine, err := os.CreateTemp(filepath.Dir(legacy.Source.Path), ".unimich-content-retired-")
	if err != nil {
		return err
	}
	name := quarantine.Name()
	if err = quarantine.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err = os.Rename(legacy.Source.Path, name); err != nil {
		_ = os.Remove(name)
		return err
	}
	file, err := os.Open(name)
	if err == nil {
		hash := sha256.New()
		_, err = io.Copy(hash, &contentCopyReader{ctx: ctx, reader: file})
		_ = file.Close()
		if err == nil && !bytes.Equal(hash.Sum(nil), legacy.Evidence.FileSHA256) {
			err = errors.New("Legacy retirement changed")
		}
	}
	if err != nil {
		// Link 不覆盖后来出现的新文件；恢复失败时保留隔离内容以供恢复，绝不删除未知字节。
		if os.Link(name, legacy.Source.Path) == nil {
			_ = os.Remove(name)
		}
		return err
	}
	if err = os.Remove(name); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(name))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

// OpenLegacyVersion 在 ctx 下为内部证明读取稳定旧源，引用版本先恢复逻辑字节；调用者继续验证 SHA-256。
func (s *ContentFiles) OpenLegacyVersion(ctx context.Context, legacy domain.LegacyContentEvidence) (io.ReadCloser, error) {
	if err := s.CheckLegacySignature(ctx, legacy); err != nil {
		return nil, err
	}
	file, signature, err := openStableContent(legacy.Source.Path)
	if err != nil {
		return nil, err
	}
	if hint := domain.ContentFileHint(signature); hint == "" || hint != domain.ContentFileHint(legacy.Signature) {
		_ = file.Close()
		return nil, errors.New("Legacy source changed")
	}
	if len(legacy.Source.Recovery) == 0 {
		return file, nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 64*1024*1024+1))
	if err != nil {
		return nil, err
	}
	data, err = domain.RestoreBackupImage(data, legacy.Source.Recovery)
	if err != nil {
		return nil, err
	}
	if err = checkStableContent(file, legacy.Source.Path, signature); err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp("", "unimich-content-proof-")
	if err != nil {
		return nil, err
	}
	image := &recoveredImage{directory: directory, path: filepath.Join(directory, "original")}
	target, err := os.OpenFile(image.path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		_ = image.cleanup()
		return nil, err
	}
	if _, err = target.Write(data); err == nil {
		_, err = target.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = target.Close()
		_ = image.cleanup()
		return nil, err
	}
	return &recoveredImageFile{File: target, image: image}, nil
}

// Publish 从 source 同步复制到独占随机路径，expected 必须来自本次稳定读取。
// 返回前校验实际完整 SHA-256、文件大小并 fsync 文件和目录；失败只移除本次新文件。
// 此处不创建数据库引用；崩溃留下的未登记对象只能由后续显式孤儿回收处理。
func (s *ContentFiles) Publish(ctx context.Context, source string, expected domain.ContentEvidence) (string, error) {
	if expected.Version != domain.ContentFingerprintVersion || len(expected.FileSHA256) != sha256.Size || expected.Size <= 0 {
		return "", errors.New("Invalid content publication evidence")
	}
	input, signature, err := openStableContent(source)
	if err != nil {
		return "", err
	}
	defer input.Close()
	var random [24]byte
	if _, err = rand.Read(random[:]); err != nil {
		return "", err
	}
	name := hex.EncodeToString(random[:]) + ".content"
	if extension := strings.ToLower(filepath.Ext(source)); len(extension) <= 16 && domain.MediaType(extension) != "" {
		name += extension
	}
	output, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		_ = output.Close()
		if !keep {
			_ = s.root.Remove(name)
		}
	}()
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(output, hash), &contentCopyReader{ctx: ctx, reader: input})
	if err == nil {
		err = checkStableContent(input, source, signature)
	}
	if err == nil && (size != expected.Size || !bytes.Equal(hash.Sum(nil), expected.FileSHA256)) {
		err = errors.New("Content publication changed")
	}
	if err == nil {
		err = output.Chmod(0440)
	}
	if err == nil {
		err = output.Sync()
	}
	if err == nil {
		err = output.Close()
	}
	if err == nil {
		err = s.syncDirectory()
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return "", err
	}
	keep = true
	return filepath.Join(s.location, name), nil
}

// OpenVersion 校验 object 的不可变完整摘要，再按目标 evidence 返回独立可定位版本流。
// 整文件版本直接返回只读句柄；图像配方恢复到请求专属临时文件，Close 清理该临时文件。
func (s *ContentFiles) OpenVersion(ctx context.Context, object domain.ContentObject, evidence domain.ContentEvidence) (io.ReadSeekCloser, error) {
	if object.State != "ready" || object.Evidence.Version != evidence.Version || object.Evidence.Kind != evidence.Kind || object.Evidence.Format != evidence.Format || object.Evidence.Fingerprint != evidence.Fingerprint {
		return nil, errors.New("Invalid content version identity")
	}
	name, err := s.relative(object.Path)
	if err != nil {
		return nil, err
	}
	file, err := s.root.Open(name)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = file.Close()
		}
	}()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("Invalid content object file")
	}
	method, err := object.Evidence.Method()
	if err != nil {
		return nil, err
	}
	actual, err := domain.InspectContentStreamForMethod(ctx, file, method)
	if err != nil {
		return nil, err
	}
	if actual.Size != object.Evidence.Size || !bytes.Equal(actual.FileSHA256, object.Evidence.FileSHA256) {
		return nil, errors.New("Content object integrity failure")
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if evidence.Kind == "whole-file" {
		if evidence.Version != actual.Version || evidence.Fingerprint != actual.Fingerprint || evidence.Size != actual.Size || !bytes.Equal(evidence.FileSHA1, actual.FileSHA1) || !bytes.Equal(evidence.FileSHA256, actual.FileSHA256) {
			return nil, errors.New("Content version integrity failure")
		}
		keep = true
		return file, nil
	}
	if info.Size() > 64*1024*1024 {
		return nil, errors.New("Content image exceeds recovery limit")
	}
	data, err := io.ReadAll(io.LimitReader(file, 64*1024*1024+1))
	if err != nil {
		return nil, err
	}
	restored, err := domain.VerifyContentVersion(data, evidence)
	if err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp("", "unimich-content-version-")
	if err != nil {
		return nil, err
	}
	image := &recoveredImage{directory: directory, path: filepath.Join(directory, "original")}
	target, err := os.OpenFile(image.path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		_ = image.cleanup()
		return nil, err
	}
	_, err = target.Write(restored)
	if err == nil {
		_, err = target.Seek(0, io.SeekStart)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = target.Close()
		_ = image.cleanup()
		return nil, err
	}
	return &recoveredImageFile{File: target, image: image}, nil
}

// RemoveCollected 仅移除已经由目录事务标记 deleting 的 object，重复回收安全。
// 调用方必须持有同指纹锁；对象路径不接受用户输入，删除成功后才能完成目录回收事务。
func (s *ContentFiles) RemoveCollected(ctx context.Context, object domain.ContentObject) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if object.State != "deleting" {
		return errors.New("Content is not collecting")
	}
	name, err := s.relative(object.Path)
	if err != nil {
		return err
	}
	err = s.root.Remove(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return s.syncDirectory()
}

// relative 将 path 限制为本根目录直接拥有的随机内容文件，不允许子目录或链接别名。
func (s *ContentFiles) relative(path string) (string, error) {
	name, err := filepath.Rel(s.location, path)
	if err != nil || len(name) < 56 || len(name) > 72 || filepath.Base(name) != name || !strings.HasPrefix(name[48:], ".content") {
		return "", errors.New("Invalid content object path")
	}
	if len(name) > 56 && domain.MediaType(name[56:]) == "" {
		return "", errors.New("Invalid content extension")
	}
	if _, err = hex.DecodeString(name[:48]); err != nil {
		return "", errors.New("Invalid content object name")
	}
	info, err := s.root.Lstat(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err == nil && !info.Mode().IsRegular() {
		return "", errors.New("Invalid content object type")
	}
	return name, nil
}

// syncDirectory 将内容目录增删落盘，避免成功回执后重启丢失目录项。
func (s *ContentFiles) syncDirectory() error {
	directory, err := s.root.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

// openStableContent 固定 source 的文件句柄与 inode 签名；拒绝链接及读取前后的路径替换。
func openStableContent(source string) (*os.File, string, error) {
	signature, err := backupStablePath(source)
	if err != nil {
		return nil, "", err
	}
	file, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, "", err
	}
	if err = checkStableContent(file, source, signature); err != nil {
		_ = file.Close()
		return nil, "", err
	}
	return file, signature, nil
}

// checkStableContent 比较已打开 file 与 source 当前签名，变化直接失败，不生成可信证据。
func checkStableContent(file *os.File, source, signature string) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	opened, err := backupSignature(info)
	if err != nil {
		return err
	}
	current, err := backupStablePath(source)
	if err != nil {
		return err
	}
	if current != signature || opened != signature {
		return errors.New("Content source changed")
	}
	return nil
}

// contentCopyReader 借用调用方 ctx 和 reader，在每次磁盘块复制前响应取消。
type contentCopyReader struct {
	ctx    context.Context
	reader io.Reader
}

// Read 把 buffer 传给底层流；取消时不继续读取或发布文件。
func (r *contentCopyReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}
