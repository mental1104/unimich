package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestBackupExclusivePublication 验证完整写入后才发布、已有文件不覆盖、取消与越界失败不遗留临时文件。
func TestBackupExclusivePublication(t *testing.T) {
	directory := t.TempDir()
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err = copyExclusiveBackup(context.Background(), root, bytes.NewBufferString("original"), "photo.jpg", 0600); err != nil {
		t.Fatal(err)
	}
	if err = copyExclusiveBackup(context.Background(), root, bytes.NewBufferString("replacement"), "photo.jpg", 0600); !errors.Is(err, os.ErrExist) {
		t.Fatalf("Expected existing-file rejection: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(directory, "photo.jpg"))
	if err != nil || string(data) != "original" {
		t.Fatal("Existing original changed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = copyExclusiveBackup(ctx, root, bytes.NewBufferString("cancelled"), "cancel.jpg", 0600); !errors.Is(err, context.Canceled) {
		t.Fatalf("Expected cancellation: %v", err)
	}
	outside := t.TempDir()
	if err = os.Symlink(outside, filepath.Join(directory, "escape")); err != nil {
		t.Fatal(err)
	}
	if err = copyExclusiveBackup(context.Background(), root, bytes.NewBufferString("escape"), "escape/photo.jpg", 0600); err == nil {
		t.Fatal("Escaping symlink accepted")
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 2 {
		t.Fatalf("Publication left temporary files: %v %v", entries, err)
	}
	entries, err = os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("Publication escaped its root")
	}
}
