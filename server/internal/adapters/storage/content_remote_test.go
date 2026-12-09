package storage

import (
	"context"
	"crypto/sha1"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
)

// inventoryTestComputer 用合成字节模拟受信远端，after允许在回执前注入源变化。
type inventoryTestComputer struct {
	after     func()
	failure   string
	transport bool
	short     bool
}

// InspectContent 在ctx下读取借用source，不访问网络；返回合成故障或现有算法证据供NAS校验。
func (c inventoryTestComputer) InspectContent(ctx context.Context, source io.Reader, size int64, recovery []byte) (domain.ContentEvidence, string, error) {
	if c.transport {
		return domain.ContentEvidence{}, "", errors.New("Synthetic disconnect")
	}
	if c.short {
		return domain.ContentEvidence{Version: 1, Size: size, Fingerprint: "unused", Kind: "whole-file", FileSHA1: make([]byte, 20), FileSHA256: make([]byte, 32)}, "", nil
	}
	evidence, err := domain.InspectContentStream(ctx, source)
	if c.after != nil {
		c.after()
	}
	return evidence, c.failure, err
}

// TestRemoteInventorySafety 用临时文件验证签名变化、摘要不符、截断与断连不会被记为覆盖。
// t接收所有断言，读槽仅借用一次；不写真实索引、队列或媒体。
func TestRemoteInventorySafety(t *testing.T) {
	local, err := NewContentFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	path := filepath.Join(t.TempDir(), "source")
	data := []byte("owned synthetic original")
	checksum := sha1.Sum(data)
	source := domain.ContentInventorySource{Path: path, Checksum: checksum[:]}
	for _, mode := range []string{"ok", "changed", "checksum", "short", "disconnect", "parse", "offline"} {
		t.Run(mode, func(t *testing.T) {
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			current := source
			computer := inventoryTestComputer{}
			want := ""
			switch mode {
			case "changed":
				computer.after = func() {
					if err := os.WriteFile(path, []byte("changed original"), 0600); err != nil {
						t.Error(err)
					}
				}
				want = "source-changed"
			case "checksum":
				current.Checksum = make([]byte, 20)
				want = "checksum-mismatch"
			case "short":
				computer.short = true
			case "disconnect":
				computer.transport = true
			case "parse":
				computer.failure = "fingerprint-failed"
				want = "fingerprint-failed"
			case "offline":
				current.Offline = true
				want = "offline"
			}
			reads := make(chan struct{}, 1)
			files := NewRemoteInventoryFiles(local, computer, reads)
			got, err := files.InspectInventory(context.Background(), current)
			if mode == "disconnect" || mode == "short" {
				if err == nil {
					t.Fatal("Incomplete computation accepted")
				}
			} else if err != nil || got.Failure != want || (want == "" && got.Signature == "") {
				t.Fatalf("NAS validation differs: %v %s", err, got.Failure)
			}
			if len(reads) != 0 {
				t.Fatal("Read slot leaked")
			}
		})
	}
}
