//go:build linux

package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

// TestBtrfsContentDedupe 在显式自有 Btrfs 目录验证真实内核共享、取消、差异拒绝及后续写时复制隔离。
func TestBtrfsContentDedupe(t *testing.T) {
	root := os.Getenv("UNIMICH_BTRFS_TEST_DIR")
	if root == "" {
		t.Skip("Owned Btrfs scratch directory required")
	}
	dir, err := os.MkdirTemp(root, "unimich-dedupe-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	data := bytes.Repeat([]byte("synthetic extent sharing evidence"), 50000)
	for _, p := range []string{a, b} {
		if err = os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	original, _ := os.Stat(b)
	beforeSignature, _ := backupStablePath(b)
	digest := sha256.Sum256(data)
	if n, err := ShareIdenticalFileRanges(context.Background(), a, b, digest[:]); err != nil || n != uint64(len(data)) {
		t.Fatal(n, err)
	}
	after, _ := os.Stat(b)
	afterSignature, _ := backupStablePath(b)
	if beforeSignature != afterSignature {
		t.Fatal("Dedupe invalidated persisted file signature")
	}
	if !os.SameFile(original, after) || !original.ModTime().Equal(after.ModTime()) {
		t.Fatal("Dedupe replaced identity or date")
	}
	file, err := os.OpenFile(b, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteAt([]byte("X"), 0)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(a)
	if !bytes.Equal(got, data) {
		t.Fatal("Write propagated to other owner")
	}
	if _, err = ShareIdenticalFileRanges(context.Background(), a, b, digest[:]); err == nil {
		t.Fatal("Changed target accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = ShareIdenticalFileRanges(ctx, a, b, digest[:]); err == nil {
		t.Fatal("Cancellation ignored")
	}
	link := filepath.Join(dir, "link")
	if err = os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	if _, err = ShareIdenticalFileRanges(context.Background(), a, link, digest[:]); err == nil {
		t.Fatal("Symlink accepted")
	}
}
