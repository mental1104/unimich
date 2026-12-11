package storage

import (
	"context"
	"crypto/sha1"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInventoryFilesystemEvidence 验证本地和远端适配器得到同一卷身份，文件变化仍改变完整签名。
func TestInventoryFilesystemEvidence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "source")
	data := []byte("synthetic filesystem evidence")
	digest := sha1.Sum(data)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	files, err := NewContentFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	source := domain.ContentInventorySource{Path: path, Checksum: digest[:]}
	fs, err := files.InventoryFilesystem(ctx, source)
	if err != nil || !strings.HasPrefix(fs, "fs1:") {
		t.Fatal("Stable filesystem unavailable", fs, err)
	}
	before, err := files.InventorySignature(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	record, err := files.InspectInventory(ctx, source)
	if err != nil || record.Failure != "" || record.Filesystem != fs {
		t.Fatal("Filesystem evidence not retained", err, record.Failure)
	}
	remote := NewRemoteInventoryFiles(files, nil, make(chan struct{}, 1))
	if got, err := remote.InventoryFilesystem(ctx, source); err != nil || got != fs {
		t.Fatal("Remote adapter changed filesystem identity", err)
	}
	if err = os.WriteFile(path, append(data, 'x'), 0600); err != nil {
		t.Fatal(err)
	}
	after, err := files.InventorySignature(ctx, source)
	if err != nil || before == after {
		t.Fatal("File change lost", err)
	}
	if got, err := files.InventoryFilesystem(ctx, source); err != nil || got != fs {
		t.Fatal("File change confused volume identity", err)
	}
}
