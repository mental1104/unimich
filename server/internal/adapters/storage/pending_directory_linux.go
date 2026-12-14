//go:build linux

package storage

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"golang.org/x/sys/unix"
)

type PendingDigests struct{ SHA1, SHA256 []byte }

// CheckPendingFile 只读核验单一原片、关联文件和目标位置。调用方另行检查库归属与写权限。
func CheckPendingFile(ctx context.Context, from, to string, checksum PendingDigests) error {
	return pendingFile(ctx, from, to, checksum, false)
}

// MovePendingFile 在同一挂载上移入既有目录或为游戏截图补编号，不复制、不覆盖、不创建目录。
func MovePendingFile(ctx context.Context, from, to string, checksum PendingDigests) error {
	return pendingFile(ctx, from, to, checksum, true)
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
	} else if s.Mode&unix.S_IFMT != unix.S_IFREG || s.Nlink != 1 || s.Size == 0 || s.Size > 64*1024*1024 {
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
func pendingCompanions(ctx context.Context, dir *os.File, name string, source bool) error {
	stem := strings.TrimSuffix(name, filepath.Ext(name))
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
				return unix.EEXIST
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func pendingFile(ctx context.Context, from, to string, checksum PendingDigests, write bool) error {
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
	if left.mount != right.mount || left.major != right.major || left.minor != right.minor {
		return unix.EXDEV
	}
	sfd, dfd := int(src.Fd()), int(dst.Fd())
	name, target := filepath.Base(from), filepath.Base(to)
	before, err := pendingStat(sfd, name, false)
	if err != nil {
		return err
	}
	if before.mount != left.mount {
		return unix.EXDEV
	}
	if err = pendingCompanions(ctx, src, name, true); err != nil {
		return err
	}
	if err = pendingCompanions(ctx, dst, target, false); err != nil {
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
	if err := ctx.Err(); err != nil || !write {
		return err
	}
	// 唯一写入点。不支持 RENAME_NOREPLACE 的文件系统直接拒绝，不回退到覆盖或复制后删除。
	return unix.Renameat2(sfd, name, dfd, target, unix.RENAME_NOREPLACE)
}
