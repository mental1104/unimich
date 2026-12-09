package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// FutoRestoreStateFiles 使用显式 StatePath 承接原恢复点配置文件；构造无文件或数据库副作用。
type FutoRestoreStateFiles struct{ StatePath string }

// TemporaryRestoreDirectory 创建原 /tmp/yucca* 私有目录，与原文件系统调用一样不接取消信号，也不隐式删除临时树。
func (s *FutoRestoreStateFiles) TemporaryRestoreDirectory(_ context.Context) (string, error) {
	return os.MkdirTemp("", "yucca")
}

// CopyRestoredState 将 temporary/restoredPath 合并到配置 StatePath；不清空旧目录，不导入旧 SQLite。
// 与原无 signal 的 cp 一样不在中途取消文件拷贝；取消由前后真实工具和任务执行器处理，已写内容不回滚。
func (s *FutoRestoreStateFiles) CopyRestoredState(_ context.Context, temporary, restoredPath string) error {
	source := filepath.Join(temporary, restoredPath)
	// Node path.join 保留最后输入的尾部 /；过滤器按原字符串判断，不能让 Go Clean 改变 .sqlite3/ 的含义。
	if strings.HasSuffix(restoredPath, string(filepath.Separator)) && source != string(filepath.Separator) {
		source += string(filepath.Separator)
	}
	e := copyFutoState(source, s.StatePath)
	// 原 cp 缺失源目录的公开任务错误是 Node lstat ENOENT；保留真实路径及原消息，不伪造成功。
	var pathError *os.PathError
	if errors.As(e, &pathError) && pathError.Op == "lstat" && os.IsNotExist(e) {
		return fmt.Errorf("ENOENT: no such file or directory, lstat '%s'", pathError.Path)
	}
	return e
}

// futoCopySubdirectory 按原绝对路径组件判断 child 是否位于 parent 自身或子目录，避免递归复制自身。
func futoCopySubdirectory(parent, child string) bool {
	p, e := filepath.Abs(parent)
	if e != nil {
		return false
	}
	c, e := filepath.Abs(child)
	if e != nil {
		return false
	}
	r, e := filepath.Rel(p, c)
	return e == nil && (r == "." || r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)))
}

// copyFutoState 按原 cp 的顺序过滤、lstat 和合并；已有目录保留模式，文件先 unlink 再拷贝，链接不解引用。
func copyFutoState(source, target string) error {
	if strings.HasSuffix(source, ".sqlite3") {
		return nil
	}
	src, e := os.Lstat(source)
	if e != nil {
		return e
	}
	dst, e := os.Lstat(target)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if dst != nil {
		if os.SameFile(src, dst) {
			return errors.New("Restore state source and destination are the same")
		}
		if src.IsDir() != dst.IsDir() {
			return errors.New("Restore state directory and file types conflict")
		}
	}
	if src.IsDir() && futoCopySubdirectory(source, target) {
		return errors.New("Restore state destination is inside source")
	}
	// 原 cp 同时比较父目录 inode；链接父路径也不能绕过复制自身的检查。
	sourceParent, _ := filepath.Abs(filepath.Dir(filepath.Clean(source)))
	parent, _ := filepath.Abs(filepath.Dir(target))
	for parent != sourceParent && parent != filepath.Dir(parent) {
		stat, err := os.Stat(parent)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return err
		}
		if os.SameFile(src, stat) {
			return errors.New("Restore state destination parent is source")
		}
		parent = filepath.Dir(parent)
	}
	if e = os.MkdirAll(filepath.Dir(target), 0777); e != nil {
		return e
	}
	mode := src.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	if src.IsDir() {
		created := dst == nil
		if created {
			if e = os.Mkdir(target, 0777); e != nil {
				return e
			}
		}
		dir, e := os.Open(source)
		if e != nil {
			return e
		}
		entries, e := dir.ReadDir(-1)
		closed := dir.Close()
		if e != nil {
			return e
		}
		if closed != nil {
			return closed
		}
		// ReadDir(-1) 保留文件系统遍历顺序，不排序，以保留原部分失败的写入先后。
		for _, entry := range entries {
			if e = copyFutoState(filepath.Join(source, entry.Name()), filepath.Join(target, entry.Name())); e != nil {
				return e
			}
		}
		if created {
			return os.Chmod(target, mode)
		}
		return nil
	}
	if src.Mode()&os.ModeSymlink != 0 {
		return copyFutoStateLink(source, target, dst)
	}
	if !src.Mode().IsRegular() {
		return errors.New("Unsupported restore state file type")
	}
	if dst != nil {
		if e = os.Remove(target); e != nil {
			return e
		}
	}
	input, e := os.Open(source)
	if e != nil {
		return e
	}
	defer input.Close()
	output, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0666)
	if e != nil {
		return e
	}
	_, copied := io.Copy(output, input)
	closed := output.Close()
	if copied != nil {
		return copied
	}
	if closed != nil {
		return closed
	}
	return os.Chmod(target, mode)
}

// copyFutoStateLink 保留原非 verbatimSymlinks 默认：相对源链接转成临时树中的绝对目标，不跟随链接复制内容。
// 已有普通文件不被链接覆盖；已有链接须通过目录祖先检查后才 unlink，避免破坏源树。
func copyFutoStateLink(source, target string, dst os.FileInfo) error {
	link, e := os.Readlink(source)
	if e != nil {
		return e
	}
	if !filepath.IsAbs(link) {
		link, e = filepath.Abs(filepath.Join(filepath.Dir(source), link))
		if e != nil {
			return e
		}
	}
	if dst != nil {
		old, e := os.Readlink(target)
		if e != nil {
			return os.Symlink(link, target)
		}
		if !filepath.IsAbs(old) {
			old, e = filepath.Abs(filepath.Join(filepath.Dir(target), old))
			if e != nil {
				return e
			}
		}
		stat, e := os.Stat(source)
		if e != nil {
			return e
		}
		if stat.IsDir() && (futoCopySubdirectory(link, old) || futoCopySubdirectory(old, link)) {
			return errors.New("Restore state symbolic link directory conflict")
		}
		if e = os.Remove(target); e != nil {
			return e
		}
	}
	return os.Symlink(link, target)
}
