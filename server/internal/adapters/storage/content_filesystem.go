package storage

import (
	"context"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"golang.org/x/sys/unix"
	"os"
)

// contentFilesystem 以已打开文件的文件系统ID固定持久身份，不把重启后的临时设备号当作卷身份。
// 不可提供ID的文件系统保留旧严格比较，不推测或忽略设备号。
func contentFilesystem(file *os.File) (string, error) {
	var st unix.Statfs_t
	if err := unix.Fstatfs(int(file.Fd()), &st); err != nil {
		return "", err
	}
	if st.Fsid.Val[0] == 0 && st.Fsid.Val[1] == 0 {
		return "", nil
	}
	return fmt.Sprintf("fs1:%x:%x:%x", st.Type, uint32(st.Fsid.Val[0]), uint32(st.Fsid.Val[1])), nil
}

// InventoryFilesystem 只读取稳定文件身份，不读取原片字节。
func (s *ContentFiles) InventoryFilesystem(ctx context.Context, source domain.ContentInventorySource) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	file, signature, err := openStableContent(source.Path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	filesystem, err := contentFilesystem(file)
	if err != nil {
		return "", err
	}
	return filesystem, checkStableContent(file, source.Path, signature)
}

func (s *RemoteInventoryFiles) InventoryFilesystem(ctx context.Context, source domain.ContentInventorySource) (string, error) {
	return s.local.InventoryFilesystem(ctx, source)
}
