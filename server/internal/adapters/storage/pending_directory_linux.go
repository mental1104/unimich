//go:build linux

package storage

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"golang.org/x/sys/unix"
)

type PendingDigests struct{ SHA1, SHA256 []byte }

// PendingIndependentFile 是已由数据库确认独立的同名资产的不可变证据。
type PendingIndependentFile struct {
	Name         string
	SHA1, SHA256 []byte
}

// ErrPendingPublished 表示目标或暂存文件可能已发布，调用方必须保留恢复记录。
var ErrPendingPublished = errors.New("pending file publication requires recovery")

func pendingTransferName(from, to string) string {
	h := sha256.Sum256([]byte(from + "\x00" + to))
	return ".immich-pending-" + hex.EncodeToString(h[:])
}

// PendingTransferPath 可从恢复记录直接定位跨挂载暂存文件。
func PendingTransferPath(from, to string) string {
	return filepath.Join(filepath.Dir(to), pendingTransferName(from, to))
}

func pendingNoXattrs(fd int) bool {
	return pendingNoXattrsWith(func(buf []byte) (int, error) { return unix.Flistxattr(fd, buf) })
}

func pendingNoXattrsWith(list func([]byte) (int, error)) bool {
	size, err := list(nil)
	if err != nil || size < 0 || size > 64*1024 {
		return false
	}
	if size == 0 {
		return true
	}
	// 某些文件系统返回上限而不是实际长度；以第二次读取的实际字节数为准。
	actual, err := list(make([]byte, size))
	return err == nil && actual == 0
}

// CheckPendingFile 只读核验单一原片、关联文件和目标位置。调用方另行检查库归属与写权限。
func CheckPendingFile(ctx context.Context, from, to string, checksum PendingDigests) error {
	return pendingFile(ctx, from, to, checksum, false, nil)
}

// MovePendingFile 在同一挂载上移入既有目录或为游戏截图补编号，不复制、不覆盖、不创建目录。
func MovePendingFile(ctx context.Context, from, to string, checksum PendingDigests) error {
	return pendingFile(ctx, from, to, checksum, true, nil)
}

func CheckPendingFileIndependent(ctx context.Context, from, to string, checksum PendingDigests, independent []PendingIndependentFile) error {
	return pendingFile(ctx, from, to, checksum, false, independent)
}

func MovePendingFileIndependent(ctx context.Context, from, to string, checksum PendingDigests, independent []PendingIndependentFile) error {
	return pendingFile(ctx, from, to, checksum, true, independent)
}

var (
	pendingScreenshot = regexp.MustCompile(`^[0-9]{14}_[0-9]+\.[A-Za-z0-9]+$`)
	pendingGamePrefix = regexp.MustCompile(`^[0-9]{3,10}_$`)
)

func validPendingMove(from, to string) bool {
	if from == to || !filepath.IsAbs(from) || !filepath.IsAbs(to) || filepath.Clean(from) != from || filepath.Clean(to) != to {
		return false
	}
	name := filepath.Base(from)
	media := domain.MediaType(filepath.Ext(name))
	if strings.HasPrefix(name, ".") || media == "" {
		return false
	}
	target := filepath.Base(to)
	if name == target {
		return true
	}
	if filepath.Dir(from) != filepath.Dir(to) || media != "IMAGE" || !pendingScreenshot.MatchString(name) {
		return false
	}
	_, err := time.Parse("20060102150405", name[:14])
	prefix, ok := strings.CutSuffix(target, name)
	return err == nil && ok && pendingGamePrefix.MatchString(prefix)
}

// 目录和文件都固定到描述符。statx 的挂载号还能识别同一设备的两个独立 bind mount。
type pendingIdentity struct {
	mount, ino, size uint64
	major, minor     uint32
	ctime            unix.StatxTimestamp
}

func pendingStat(fd int, name string, dir bool) (pendingIdentity, error) {
	const mask = unix.STATX_MNT_ID | unix.STATX_INO | unix.STATX_CTIME | unix.STATX_SIZE | unix.STATX_TYPE | unix.STATX_NLINK
	var s unix.Statx_t
	if err := unix.Statx(fd, name, unix.AT_SYMLINK_NOFOLLOW|unix.AT_EMPTY_PATH, mask, &s); err != nil {
		return pendingIdentity{}, err
	}
	if s.Mask&mask != mask {
		return pendingIdentity{}, unix.ENOTSUP
	}
	if dir {
		if s.Mode&unix.S_IFMT != unix.S_IFDIR {
			return pendingIdentity{}, unix.ENOTDIR
		}
	} else if s.Mode&unix.S_IFMT != unix.S_IFREG || s.Nlink != 1 || s.Size == 0 {
		return pendingIdentity{}, errors.New("pending source is not a single regular file")
	}
	return pendingIdentity{s.Mnt_id, s.Ino, s.Size, s.Dev_major, s.Dev_minor, s.Ctime}, nil
}

func pendingParent(path string) (*os.File, pendingIdentity, error) {
	const flags = unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	fd, err := unix.Open("/", flags, 0)
	if err != nil {
		return nil, pendingIdentity{}, err
	}
	// 逐级 openat 并固定父目录；只在最后一级设置 O_NOFOLLOW 仍会跟随中间链接。
	for part := range strings.SplitSeq(filepath.Dir(path), "/") {
		if part == "" {
			continue
		}
		next, err := unix.Openat(fd, part, flags, 0)
		unix.Close(fd)
		if err != nil {
			return nil, pendingIdentity{}, err
		}
		fd = next
	}
	id, err := pendingStat(fd, "", true)
	if err == nil {
		err = unix.Faccessat(fd, ".", unix.W_OK|unix.X_OK, 0)
	}
	if err != nil {
		unix.Close(fd)
		return nil, pendingIdentity{}, err
	}
	return os.NewFile(uintptr(fd), "pending-directory"), id, nil
}

// 包括不同大小写的同 stem 旁车、RAW/JPEG、Live Photo，以及附加在完整文件名后的旁车。
func pendingCompanions(ctx context.Context, dir *os.File, name string, source bool, independent []PendingIndependentFile) error {
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	allowed := make(map[string]PendingIndependentFile, len(independent))
	for _, candidate := range independent {
		if !source || candidate.Name == name || filepath.Base(candidate.Name) != candidate.Name || len(candidate.SHA1) != sha1.Size || len(candidate.SHA256) != sha256.Size {
			return unix.EINVAL
		}
		if _, exists := allowed[candidate.Name]; exists {
			return unix.EINVAL
		}
		allowed[candidate.Name] = candidate
	}
	seen := make(map[string]bool, len(allowed))
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, err := dir.Readdirnames(256)
		for _, other := range names {
			if source && other == name {
				continue
			}
			base := strings.TrimSuffix(other, filepath.Ext(other))
			if strings.EqualFold(other, name) || strings.EqualFold(base, stem) || strings.EqualFold(base, name) {
				candidate, ok := allowed[other]
				if !ok || domain.MediaType(filepath.Ext(other)) == "" || strings.EqualFold(other, name) {
					return unix.EEXIST
				}
				fd, e := unix.Openat(int(dir.Fd()), other, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
				if e != nil {
					return e
				}
				file := os.NewFile(uintptr(fd), "pending-independent")
				before, e := pendingStat(fd, "", false)
				if e == nil && before.size > 64*1024*1024 && domain.MediaType(filepath.Ext(other)) != "VIDEO" {
					e = errors.New("pending independent image is too large")
				}
				if e == nil {
					one, two := sha1.New(), sha256.New()
					var n int64
					n, e = io.Copy(io.MultiWriter(one, two), workerLibraryReader{ctx, file})
					if e == nil && (uint64(n) != before.size || !bytes.Equal(one.Sum(nil), candidate.SHA1) || !bytes.Equal(two.Sum(nil), candidate.SHA256)) {
						e = unix.ESTALE
					}
					if after, statErr := pendingStat(fd, "", false); e == nil && (statErr != nil || after != before) {
						e = unix.ESTALE
					}
					if after, statErr := pendingStat(int(dir.Fd()), other, false); e == nil && (statErr != nil || after != before) {
						e = unix.ESTALE
					}
				}
				file.Close()
				if e != nil {
					return e
				}
				seen[other] = true
			}
		}
		if err == io.EOF {
			if len(seen) != len(allowed) {
				return unix.ESTALE
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// PendingCompanionNames 只列出同 stem 候选，不判断候选是否安全或属于图库。
func PendingCompanionNames(ctx context.Context, from string) ([]string, error) {
	dir, _, err := pendingParent(from)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	name := filepath.Base(from)
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	var result []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		names, err := dir.Readdirnames(256)
		for _, other := range names {
			if other == name {
				continue
			}
			base := strings.TrimSuffix(other, filepath.Ext(other))
			if strings.EqualFold(other, name) || strings.EqualFold(base, stem) || strings.EqualFold(base, name) {
				result = append(result, other)
			}
		}
		if err == io.EOF {
			sort.Strings(result)
			return result, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func pendingFile(ctx context.Context, from, to string, checksum PendingDigests, write bool, independent []PendingIndependentFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validPendingMove(from, to) {
		return unix.EINVAL
	}
	if len(checksum.SHA1) != sha1.Size || len(checksum.SHA256) != sha256.Size {
		return unix.EINVAL
	}
	src, left, err := pendingParent(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, right, err := pendingParent(to)
	if err != nil {
		return err
	}
	defer dst.Close()
	crossMount := left.mount != right.mount || left.major != right.major || left.minor != right.minor
	sfd, dfd := int(src.Fd()), int(dst.Fd())
	name, target := filepath.Base(from), filepath.Base(to)
	before, err := pendingStat(sfd, name, false)
	if err != nil {
		return err
	}
	// 图片维持既有大小保护；视频流式计算摘要，受调用方超时约束。
	if before.size > 64*1024*1024 && domain.MediaType(filepath.Ext(from)) != "VIDEO" {
		return errors.New("pending image is too large")
	}
	if before.mount != left.mount {
		return unix.EXDEV
	}
	if err = pendingCompanions(ctx, src, name, true, independent); err != nil {
		return err
	}
	if err = pendingCompanions(ctx, dst, target, false, nil); err != nil {
		return err
	}
	fd, err := unix.Openat(sfd, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), "pending-source")
	defer file.Close()
	if opened, err := pendingStat(fd, "", false); err != nil || opened != before {
		return unix.ESTALE
	}
	one, two := sha1.New(), sha256.New()
	n, err := io.Copy(io.MultiWriter(one, two), workerLibraryReader{ctx, file})
	if err != nil {
		return err
	}
	if uint64(n) != before.size || !bytes.Equal(checksum.SHA1, one.Sum(nil)) || !bytes.Equal(checksum.SHA256, two.Sum(nil)) {
		return errors.New("pending source checksum mismatch")
	}
	// 读取原片期间父目录可能被换成链接，目标可能被占用，原片或旁车也可能变化。
	for _, pair := range []struct {
		path     string
		expected pendingIdentity
	}{{from, left}, {to, right}} {
		dir, current, err := pendingParent(pair.path)
		if err != nil {
			return err
		}
		dir.Close()
		if current != pair.expected {
			return unix.ESTALE
		}
	}
	if current, err := pendingStat(sfd, name, false); err != nil || current != before {
		return unix.ESTALE
	}
	// 读取大文件期间，独立同名文件或目标旁车可能被并发替换。
	for _, check := range []struct {
		path   string
		source bool
		files  []PendingIndependentFile
	}{{from, true, independent}, {to, false, nil}} {
		dir, _, e := pendingParent(check.path)
		if e != nil {
			return e
		}
		e = pendingCompanions(ctx, dir, filepath.Base(check.path), check.source, check.files)
		dir.Close()
		if e != nil {
			return e
		}
	}
	if crossMount {
		return copyPendingAcrossMountsIndependent(ctx, file, src, dst, from, to, before, checksum, write, nil, independent)
	}
	if err := ctx.Err(); err != nil || !write {
		return err
	}
	// 唯一写入点。不支持 RENAME_NOREPLACE 的文件系统直接拒绝，不回退到覆盖或复制后删除。
	return unix.Renameat2(sfd, name, dfd, target, unix.RENAME_NOREPLACE)
}

// copyPendingAcrossMounts 先将完整副本同步到目标目录，再无覆盖发布并移除源文件。
// 发布后任何异常都保留调用方的恢复记录；进程崩溃时暂存名由源和目标确定。
func copyPendingAcrossMounts(ctx context.Context, source, src, dst *os.File, from, to string, before pendingIdentity, checksum PendingDigests, write bool, checkpoint func(string) error) error {
	return copyPendingAcrossMountsIndependent(ctx, source, src, dst, from, to, before, checksum, write, checkpoint, nil)
}

func copyPendingAcrossMountsIndependent(ctx context.Context, source, src, dst *os.File, from, to string, before pendingIdentity, checksum PendingDigests, write bool, checkpoint func(string) error, independent []PendingIndependentFile) error {
	sfd, dfd := int(src.Fd()), int(dst.Fd())
	left, err := pendingStat(sfd, "", true)
	if err != nil {
		return err
	}
	right, err := pendingStat(dfd, "", true)
	if err != nil {
		return err
	}
	recheckParents := func() error {
		for _, pair := range []struct {
			path string
			want pendingIdentity
		}{{from, left}, {to, right}} {
			dir, got, e := pendingParent(pair.path)
			if e != nil {
				return e
			}
			dir.Close()
			// 创建暂存文件会改变目标目录 ctime 和大小，只核对目录挂载与 inode 身份。
			if got.mount != pair.want.mount || got.ino != pair.want.ino || got.major != pair.want.major || got.minor != pair.want.minor {
				return unix.ESTALE
			}
		}
		return nil
	}
	stage := pendingTransferName(from, to)
	if _, err := pendingStat(dfd, stage, false); err == nil || !errors.Is(err, unix.ENOENT) {
		return unix.EEXIST
	}
	var original unix.Stat_t
	if err := unix.Fstat(int(source.Fd()), &original); err != nil {
		return err
	}
	// 不静默丢弃 ACL 或其他扩展属性。当前版本只移动没有扩展属性的独立文件。
	if !pendingNoXattrs(int(source.Fd())) {
		return unix.ENOTSUP
	}
	if !write {
		return ctx.Err()
	}
	fd, err := unix.Openat(dfd, stage, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	temp := os.NewFile(uintptr(fd), "pending-copy")
	published := false
	defer temp.Close()
	cleanup := func(cause error) error {
		if published {
			return errors.Join(ErrPendingPublished, cause)
		}
		if e := unix.Unlinkat(dfd, stage, 0); e != nil && !errors.Is(e, unix.ENOENT) {
			return errors.Join(ErrPendingPublished, cause, e)
		}
		if e := dst.Sync(); e != nil {
			return errors.Join(ErrPendingPublished, cause, e)
		}
		return cause
	}
	if _, err = source.Seek(0, io.SeekStart); err != nil {
		return cleanup(err)
	}
	one, two := sha1.New(), sha256.New()
	n, err := io.Copy(io.MultiWriter(temp, one, two), workerLibraryReader{ctx, source})
	if err != nil || uint64(n) != before.size || !bytes.Equal(one.Sum(nil), checksum.SHA1) || !bytes.Equal(two.Sum(nil), checksum.SHA256) {
		return cleanup(errors.New("pending copy checksum mismatch"))
	}
	if err = unix.Fchown(fd, int(original.Uid), int(original.Gid)); err != nil {
		return cleanup(err)
	}
	if err = unix.Fchmod(fd, original.Mode&07777); err != nil {
		return cleanup(err)
	}
	if !pendingNoXattrs(fd) {
		return cleanup(unix.ENOTSUP)
	}
	if err = unix.UtimesNanoAt(dfd, stage, []unix.Timespec{original.Atim, original.Mtim}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return cleanup(err)
	}
	if err = temp.Sync(); err != nil {
		return cleanup(err)
	}
	// 重新读取已同步的目标副本，不能只校验写入时读取到的源数据。
	if _, err = temp.Seek(0, io.SeekStart); err != nil {
		return cleanup(err)
	}
	verifyOne, verifyTwo := sha1.New(), sha256.New()
	verified, err := io.Copy(io.MultiWriter(verifyOne, verifyTwo), workerLibraryReader{ctx, temp})
	if err != nil || uint64(verified) != before.size || !bytes.Equal(verifyOne.Sum(nil), checksum.SHA1) || !bytes.Equal(verifyTwo.Sum(nil), checksum.SHA256) {
		return cleanup(errors.New("pending copy verification failed"))
	}
	if err = unix.UtimesNanoAt(dfd, stage, []unix.Timespec{original.Atim, original.Mtim}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return cleanup(err)
	}
	if err = temp.Sync(); err != nil {
		return cleanup(err)
	}
	if checkpoint != nil {
		if err = checkpoint("copied"); err != nil {
			return cleanup(err)
		}
	}
	var copied unix.Stat_t
	if err = unix.Fstat(fd, &copied); err != nil || copied.Uid != original.Uid || copied.Gid != original.Gid || copied.Mode&07777 != original.Mode&07777 || copied.Mtim != original.Mtim {
		return cleanup(unix.ESTALE)
	}
	if err = recheckParents(); err != nil {
		return cleanup(err)
	}
	// 重开目录流，检查复制期间是否出现新的同名旁车或目标冲突。
	for _, item := range []struct {
		path   string
		source bool
	}{{from, true}, {to, false}} {
		dir, _, e := pendingParent(item.path)
		if e != nil {
			return cleanup(e)
		}
		var files []PendingIndependentFile
		if item.source {
			files = independent
		}
		e = pendingCompanions(ctx, dir, filepath.Base(item.path), item.source, files)
		dir.Close()
		if e != nil {
			return cleanup(e)
		}
	}
	if current, e := pendingStat(sfd, filepath.Base(from), false); e != nil || current != before {
		return cleanup(unix.ESTALE)
	}
	if err = ctx.Err(); err != nil {
		return cleanup(err)
	}
	if err = unix.Renameat2(dfd, stage, dfd, filepath.Base(to), unix.RENAME_NOREPLACE); err != nil {
		return cleanup(err)
	}
	published = true
	if checkpoint != nil {
		if err = checkpoint("published"); err != nil {
			return cleanup(err)
		}
	}
	if err = dst.Sync(); err != nil {
		return cleanup(err)
	}
	if err = recheckParents(); err != nil {
		return cleanup(err)
	}
	var publishedStat unix.Stat_t
	if err = unix.Fstatat(dfd, filepath.Base(to), &publishedStat, unix.AT_SYMLINK_NOFOLLOW); err != nil || publishedStat.Ino != copied.Ino || publishedStat.Dev != copied.Dev || publishedStat.Size != copied.Size || publishedStat.Mtim != copied.Mtim {
		return cleanup(unix.ESTALE)
	}
	// 发布后、删除源前再核验最终文件，目标若被外部进程替换或改写则保留恢复记录。
	if _, err = temp.Seek(0, io.SeekStart); err != nil {
		return cleanup(err)
	}
	publishedOne, publishedTwo := sha1.New(), sha256.New()
	n, err = io.Copy(io.MultiWriter(publishedOne, publishedTwo), workerLibraryReader{ctx, temp})
	if err != nil || uint64(n) != before.size || !bytes.Equal(publishedOne.Sum(nil), checksum.SHA1) || !bytes.Equal(publishedTwo.Sum(nil), checksum.SHA256) {
		return cleanup(errors.New("pending published copy verification failed"))
	}
	var checked unix.Stat_t
	if err = unix.Fstatat(dfd, filepath.Base(to), &checked, unix.AT_SYMLINK_NOFOLLOW); err != nil || checked.Ino != publishedStat.Ino || checked.Dev != publishedStat.Dev || checked.Size != publishedStat.Size || checked.Mtim != publishedStat.Mtim || checked.Ctim != publishedStat.Ctim {
		return cleanup(unix.ESTALE)
	}
	if current, e := pendingStat(sfd, filepath.Base(from), false); e != nil || current != before {
		return cleanup(unix.ESTALE)
	}
	if err = unix.Unlinkat(sfd, filepath.Base(from), 0); err != nil {
		return cleanup(err)
	}
	if checkpoint != nil {
		if err = checkpoint("unlinked"); err != nil {
			return cleanup(err)
		}
	}
	if err = src.Sync(); err != nil {
		return cleanup(err)
	}
	return nil
}
