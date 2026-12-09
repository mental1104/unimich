//go:build unix

package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// workerPeopleTestFile 在 root 的相对 path 写入合成哨兵；t 接收失败，返回绝对路径供边界检查。
func workerPeopleTestFile(t *testing.T, root, path string) string {
	t.Helper()
	absolute := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(absolute), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(absolute, []byte("worker file sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	return absolute
}

// TestWorkerPersonFilesBoundaries 验证能力根限制及取消，拒绝跨 owner/原片/中间符号链接，叶子链接只删链接。
// t 的两个临时目录都是合成夹具；测试结束后不保留任何文件或打开句柄。
func TestWorkerPersonFilesBoundaries(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	ctx := context.Background()
	owned := workerPeopleTestFile(t, root, "thumbs/alice/old-name.webp")
	foreign := workerPeopleTestFile(t, root, "thumbs/bob/keep.webp")
	original := workerPeopleTestFile(t, root, "upload/keep.jpg")
	external := workerPeopleTestFile(t, outside, "keep.jpg")
	files, err := NewWorkerPersonFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	for _, path := range []string{foreign, original, external} {
		if err := files.RemovePersonThumbnail(ctx, "alice", "group", path); err == nil {
			t.Fatalf("Unsafe deletion accepted: %s", path)
		}
		if content, err := os.ReadFile(path); err != nil || string(content) != "worker file sentinel" {
			t.Fatalf("Protected file changed: %s %v", path, err)
		}
	}
	// 目录链接试图从 alice 跳到 bob；能力根须拒绝，不能只检查输入文本的前缀。
	link := filepath.Join(root, "thumbs/alice/shared")
	if err := os.Symlink("../bob", link); err != nil {
		t.Fatal(err)
	}
	if err := files.RemovePersonThumbnail(ctx, "alice", "group", filepath.Join(link, "keep.webp")); err == nil {
		t.Fatal("Cross-owner directory symlink accepted")
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatal("Cross-owner sentinel disappeared")
	}
	leaf := filepath.Join(root, "thumbs/alice/link.webp")
	if err := os.Symlink(external, leaf); err != nil {
		t.Fatal(err)
	}
	if err := files.RemovePersonThumbnail(ctx, "alice", "group", leaf); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(leaf); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Leaf symlink was not removed")
	}
	if _, err := os.Stat(external); err != nil {
		t.Fatal("Leaf symlink target disappeared")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := files.RemovePersonThumbnail(cancelled, "alice", "group", owned); !errors.Is(err, context.Canceled) {
		t.Fatalf("Cancellation lost: %v", err)
	}
	if _, err := os.Stat(owned); err != nil {
		t.Fatal("Cancelled unlink removed file")
	}
	// Unix unlink 拒绝目录，并保留 errno 给上层诊断；不能用 os.Remove 静默删除空目录。
	directory := filepath.Join(root, "thumbs/alice/directory.jpeg")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := files.RemovePersonThumbnail(ctx, "alice", "group", directory); !errors.Is(err, syscall.EISDIR) {
		t.Fatalf("Directory errno lost: %v", err)
	}
	if info, err := os.Stat(directory); err != nil || !info.IsDir() {
		t.Fatal("Directory was incorrectly deleted")
	}
}
