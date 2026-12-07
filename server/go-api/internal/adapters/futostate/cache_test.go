package futostate

import (
	"os"
	"path/filepath"
	"testing"
)

// TestPreviousCacheBoundary 只在临时树中验证废弃缓存回收、当前缓存保留、符号链接不跟随。
func TestPreviousCacheBoundary(t *testing.T) {
	path := t.TempDir()
	previous := filepath.Join(path, "restic-cache")
	if e := os.Mkdir(previous, 0700); e != nil {
		t.Fatal(e)
	}
	state := New(nil, path, previous)
	state.discardPreviousCache()
	if _, e := os.Stat(previous); e != nil {
		t.Fatal("Active cache was deleted")
	}
	state.cachePath = filepath.Join(path, "active")
	state.discardPreviousCache()
	if _, e := os.Lstat(previous); !os.IsNotExist(e) {
		t.Fatal("Obsolete cache remains")
	}
	target := t.TempDir()
	file := filepath.Join(target, "owned1970")
	if e := os.WriteFile(file, []byte("synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(target, previous); e != nil {
		t.Fatal(e)
	}
	state.discardPreviousCache()
	if _, e := os.Stat(file); e != nil {
		t.Fatal("Cache cleanup followed symlink")
	}
	if _, e := os.Lstat(previous); !os.IsNotExist(e) {
		t.Fatal("Obsolete link remains")
	}
}
