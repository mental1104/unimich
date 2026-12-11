//go:build linux

package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// ShareIdenticalFileRanges 只请求 Btrfs 在内核逐字节比较后共享相同数据块。
// 路径、inode、权限及文件字节保持独立；以后写入由文件系统 COW 分离，绝不回退硬链接或删除。
// expected 是已核验整文件 SHA-256；ctx 取消在下一个有界块退出，已共享块无需数据回滚。
func ShareIdenticalFileRanges(ctx context.Context, source, target string, expected []byte) (uint64, error) {
	if len(expected) != sha256.Size || source == target {
		return 0, errors.New("Invalid dedupe evidence")
	}
	src, before, err := openStableContent(source)
	if err != nil {
		return 0, err
	}
	defer src.Close()
	dst, err := os.OpenFile(target, os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer dst.Close()
	stat, err := dst.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return 0, errors.New("Invalid dedupe target")
	}
	a, err := src.Stat()
	if err != nil || os.SameFile(a, stat) || a.Size() != stat.Size() || a.Size() <= 0 {
		return 0, errors.New("Dedupe identities differ")
	}
	var sf, tf unix.Statfs_t
	if err = unix.Fstatfs(int(src.Fd()), &sf); err != nil {
		return 0, err
	}
	if err = unix.Fstatfs(int(dst.Fd()), &tf); err != nil {
		return 0, err
	}
	if sf.Type != unix.BTRFS_SUPER_MAGIC || tf.Type != sf.Type {
		return 0, errors.New("Dedupe requires the same Btrfs filesystem")
	}
	verify := func(file *os.File) error {
		if _, err := file.Seek(0, 0); err != nil {
			return err
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, &contentCopyReader{ctx: ctx, reader: file}); err != nil {
			return err
		}
		if !bytes.Equal(hash.Sum(nil), expected) {
			return errors.New("Dedupe file evidence changed")
		}
		return nil
	}
	if err = verify(src); err != nil {
		return 0, err
	}
	if err = verify(dst); err != nil {
		return 0, err
	}
	if err = checkStableContent(src, source, before); err != nil {
		return 0, err
	}
	targetSignature, err := backupSignature(stat)
	if err != nil {
		return 0, err
	}
	var shared uint64
	for offset := uint64(0); offset < uint64(a.Size()); {
		if err = ctx.Err(); err != nil {
			return shared, err
		}
		length := min(uint64(1024*1024), uint64(a.Size())-offset)
		rangeData := unix.FileDedupeRange{Src_offset: offset, Src_length: length, Info: []unix.FileDedupeRangeInfo{{Dest_fd: int64(dst.Fd()), Dest_offset: offset}}}
		if err = unix.IoctlFileDedupeRange(int(src.Fd()), &rangeData); err != nil {
			return shared, err
		}
		info := rangeData.Info[0]
		if info.Status < 0 {
			return shared, syscall.Errno(-info.Status)
		}
		if info.Status != 0 || info.Bytes_deduped != length {
			return shared, fmt.Errorf("Kernel range status=%d compared=%d requested=%d", info.Status, info.Bytes_deduped, length)
		}
		shared += info.Bytes_deduped
		offset += length
	}
	if err = dst.Sync(); err != nil {
		return shared, err
	}
	if err = verify(src); err != nil {
		return shared, err
	}
	if err = verify(dst); err != nil {
		return shared, err
	}
	current, err := dst.Stat()
	if err != nil || !os.SameFile(stat, current) || current.Size() != stat.Size() || current.Mode() != stat.Mode() || !current.ModTime().Equal(stat.ModTime()) {
		return shared, errors.New("Dedupe target identity changed")
	}
	if err = checkStableContent(src, source, before); err != nil {
		return shared, err
	}
	if err = checkStableContent(dst, target, targetSignature); err != nil {
		return shared, err
	}
	return shared, nil
}
