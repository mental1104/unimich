package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestRestoreStateCopyBoundaries 验证恢复拷贝的实际 inode/链接边界：不能递归自身或穿过目标链接改写源文件。
func TestRestoreStateCopyBoundaries(t *testing.T) {
	t.Run("same-file", func(t *testing.T) {
		root := t.TempDir()
		source := filepath.Join(root, "source1970")
		mustStateWrite(t, source, "Unchanged 1970")
		if e := copyFutoState(source, source); e == nil {
			t.Fatal("Expected same-file refusal")
		}
		mustStateText(t, source, "Unchanged 1970")
	})
	t.Run("directory-descendant", func(t *testing.T) {
		root := t.TempDir()
		source := filepath.Join(root, "source1970")
		if e := os.Mkdir(source, 0700); e != nil {
			t.Fatal(e)
		}
		mustStateWrite(t, filepath.Join(source, "a1970"), "Unchanged 1970")
		target := filepath.Join(source, "child1970")
		if e := copyFutoState(source, target); e == nil {
			t.Fatal("Expected descendant refusal")
		}
		if _, e := os.Lstat(target); !os.IsNotExist(e) {
			t.Fatal("Descendant was created")
		}
		mustStateText(t, filepath.Join(source, "a1970"), "Unchanged 1970")
	})
	t.Run("directory-destination-symlink", func(t *testing.T) {
		root := t.TempDir()
		source := filepath.Join(root, "source1970")
		if e := os.Mkdir(source, 0700); e != nil {
			t.Fatal(e)
		}
		mustStateWrite(t, filepath.Join(source, "a1970"), "Unchanged 1970")
		target := filepath.Join(root, "target1970")
		if e := os.Symlink(source, target); e != nil {
			t.Fatal(e)
		}
		if e := copyFutoState(source, target); e == nil {
			t.Fatal("Expected directory/symlink refusal")
		}
		mustStateText(t, filepath.Join(source, "a1970"), "Unchanged 1970")
		if info, e := os.Lstat(target); e != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatal("Destination link was changed")
		}
	})
	t.Run("file-replaces-link-without-following", func(t *testing.T) {
		root := t.TempDir()
		source := filepath.Join(root, "source1970")
		other := filepath.Join(root, "other1970")
		target := filepath.Join(root, "target1970")
		mustStateWrite(t, source, "Restored 1970")
		mustStateWrite(t, other, "Unchanged 1970")
		if e := os.Symlink(other, target); e != nil {
			t.Fatal(e)
		}
		if e := copyFutoState(source, target); e != nil {
			t.Fatal(e)
		}
		mustStateText(t, target, "Restored 1970")
		mustStateText(t, other, "Unchanged 1970")
		if info, e := os.Lstat(target); e != nil || !info.Mode().IsRegular() {
			t.Fatal("Destination must be a regular file")
		}
	})
	t.Run("sqlite-root-filter-before-stat", func(t *testing.T) {
		root := t.TempDir()
		target := filepath.Join(root, "target1970")
		mustStateWrite(t, target, "Unchanged 1970")
		files := FutoRestoreStateFiles{StatePath: target}
		if e := files.CopyRestoredState(context.Background(), root, "missing1970.sqlite3"); e != nil {
			t.Fatal(e)
		}
		mustStateText(t, target, "Unchanged 1970")
	})
	t.Run("sqlite-directory-trailing-slash-preserved", func(t *testing.T) {
		root := t.TempDir()
		source := filepath.Join(root, "state1970.sqlite3")
		target := filepath.Join(root, "target1970")
		if e := os.Mkdir(source, 0700); e != nil {
			t.Fatal(e)
		}
		mustStateWrite(t, filepath.Join(source, "a1970"), "Restored 1970")
		files := FutoRestoreStateFiles{StatePath: target}
		if e := files.CopyRestoredState(context.Background(), root, "state1970.sqlite3/"); e != nil {
			t.Fatal(e)
		}
		mustStateText(t, filepath.Join(target, "a1970"), "Restored 1970")
	})
}

// mustStateWrite 在 t 的私有目录中建立合成文件，不允许忽略建立失败而导致边界测试假通过。
func mustStateWrite(t *testing.T, path, value string) {
	t.Helper()
	if e := os.WriteFile(path, []byte(value), 0600); e != nil {
		t.Fatal(e)
	}
}

// mustStateText 核对真实文件字节；路径均来自 t.TempDir，不读取用户配置。
func mustStateText(t *testing.T, path, value string) {
	t.Helper()
	bytes, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if string(bytes) != value {
		t.Fatal("Unexpected synthetic file contents")
	}
}
