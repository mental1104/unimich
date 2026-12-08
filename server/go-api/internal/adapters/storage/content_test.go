package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestContentFilesLifecycle 验证独立发布、外部源变更隔离、元数据恢复、Range seek、完整性及精确回收。
func TestContentFilesLifecycle(t *testing.T) {
	ctx := context.Background()
	files, err := NewContentFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	t.Setenv("TMPDIR", t.TempDir())
	raw, err := os.ReadFile("../../domain/testdata/backup-image.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct{ Source, Restored, Error string }
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	pairs := [][2][]byte{{[]byte("opaque whole file"), []byte("opaque whole file")}}
	for _, sample := range fixture.Cases {
		if sample.Error != "" || sample.Restored == "" {
			continue
		}
		left, _ := base64.StdEncoding.DecodeString(sample.Source)
		right, _ := base64.StdEncoding.DecodeString(sample.Restored)
		pairs = append(pairs, [2][]byte{left, right})
	}
	if len(pairs) < 4 {
		t.Fatal("Missing content fixture formats")
	}
	for _, pair := range pairs {
		source := filepath.Join(t.TempDir(), "source")
		if err = os.WriteFile(source, pair[0], 0600); err != nil {
			t.Fatal(err)
		}
		evidence, signature, err := files.Inspect(ctx, source)
		if err != nil || signature == "" {
			t.Fatalf("Stable inspection failed: %v", err)
		}
		path, err := files.Publish(ctx, source, evidence)
		if err != nil {
			t.Fatal(err)
		}
		logical, err := domain.InspectContent(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		inventory := domain.ContentInventorySource{Path: source, Checksum: logical.FileSHA1, Recovery: logical.Recovery}
		record, err := files.InspectInventory(ctx, inventory)
		if err != nil || record.Failure != "" || !bytes.Equal(record.Evidence.FileSHA256, logical.FileSHA256) {
			t.Fatalf("Logical inventory identity differs: %v %s", err, record.Failure)
		}
		inventory.Offline = true
		if record, err = files.InspectInventory(ctx, inventory); err != nil || record.Failure != "offline" {
			t.Fatal("Offline source counted as covered")
		}
		inventory.Offline = false
		inventory.Checksum = bytes.Repeat([]byte{0}, 20)
		if record, err = files.InspectInventory(ctx, inventory); err != nil || record.Failure != "checksum-mismatch" {
			t.Fatal("Unexpected source checksum accepted")
		}
		inventory.Checksum, inventory.Recovery, inventory.InitialChecksum = nil, nil, true
		if record, err = files.InspectInventory(ctx, inventory); err != nil || record.Failure != "" || !bytes.Equal(record.Evidence.FileSHA256, evidence.FileSHA256) {
			t.Fatal("Initial external file evidence failed")
		}
		// 源路径随后被覆盖，独立对象必须仍可恢复先前用户版本。
		if err = os.WriteFile(source, []byte("replacement"), 0600); err != nil {
			t.Fatal(err)
		}
		target, err := domain.InspectContent(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		object := domain.ContentObject{ID: "test", Path: path, State: "ready", Evidence: evidence}
		stream, err := files.OpenVersion(ctx, object, target)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = stream.Seek(3, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		actual, err := io.ReadAll(stream)
		if err != nil || !bytes.Equal(actual, pair[1][3:]) {
			t.Fatal("Recovered range differs")
		}
		if err = stream.Close(); err != nil {
			t.Fatal(err)
		}
		if entries, _ := os.ReadDir(os.Getenv("TMPDIR")); len(entries) != 0 {
			t.Fatal("Recovered temporary file leaked")
		}
		if err = files.RemoveCollected(ctx, object); err == nil {
			t.Fatal("Ready content was removed")
		}
		if _, err = files.Publish(ctx, source, evidence); err == nil {
			t.Fatal("Changed source accepted")
		}
		// 模拟介质损坏；不得以重新计算的新摘要覆盖目录中的旧证据。
		if err = os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
			t.Fatal(err)
		}
		if stream, err = files.OpenVersion(ctx, object, target); err == nil {
			_ = stream.Close()
			t.Fatal("Corrupt object accepted")
		}
		object.State = "deleting"
		if err = files.RemoveCollected(ctx, object); err != nil {
			t.Fatal(err)
		}
		if err = files.RemoveCollected(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	if entries, _ := os.ReadDir(files.location); len(entries) != 0 {
		t.Fatal("Uncommitted publication leaked")
	}
}

// TestContentFilePathBoundary 拒绝链接和越界路径，并验证取消不遗留新对象。
func TestContentFilePathBoundary(t *testing.T) {
	files, err := NewContentFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	source := filepath.Join(t.TempDir(), "source")
	if err = os.WriteFile(source, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err = os.Symlink(source, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err = files.Inspect(context.Background(), link); err == nil {
		t.Fatal("Linked source accepted")
	}
	evidence, _, err := files.Inspect(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = files.Publish(ctx, source, evidence); err == nil {
		t.Fatal("Canceled publication accepted")
	}
	object := domain.ContentObject{Path: source, State: "deleting"}
	if err = files.RemoveCollected(context.Background(), object); err == nil {
		t.Fatal("External removal accepted")
	}
	if entries, _ := os.ReadDir(files.location); len(entries) != 0 {
		t.Fatal("Canceled publication leaked")
	}
}
