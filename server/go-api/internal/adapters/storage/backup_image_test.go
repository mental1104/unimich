package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRecoveredMediaLifecycle 使用冻结合成配方验证原片/ZIP字节、提前关闭、失败清理与源文件不变。
func TestRecoveredMediaLifecycle(t *testing.T) {
	raw, err := os.ReadFile("../../domain/testdata/backup-image.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		HTTP  []struct{ Format, Phone, Source, Recipe string }
		Cases []struct{ Label, Recipe string }
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	sample := fixture.HTTP[0]
	source, _ := base64.StdEncoding.DecodeString(sample.Source)
	phone, _ := base64.StdEncoding.DecodeString(sample.Phone)
	recipe, _ := base64.StdEncoding.DecodeString(sample.Recipe)
	location := t.TempDir()
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	path := filepath.Join(location, "source.jpg")
	if err = os.WriteFile(path, source, 0600); err != nil {
		t.Fatal(err)
	}
	files, err := NewMediaFiles(location, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	ctx := context.Background()
	stream, stat, extension, err := files.OpenRecoveredMedia(ctx, path, recipe)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Size != int64(len(phone)) || extension != "jpg" {
		t.Fatal("Recovered file metadata mismatch")
	}
	if _, err = stream.Seek(5, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	part := make([]byte, 19)
	if _, err = io.ReadFull(stream, part); err != nil || !bytes.Equal(part, phone[5:24]) {
		t.Fatal("Recovered seek bytes differ")
	}
	if err = stream.Close(); err != nil {
		t.Fatal(err)
	}
	assertRecoveryTempEmpty(t, temp)
	entry := domain.ArchiveEntry{Path: path, Name: "phone.jpg", BackupMetadata: recipe}
	archive, err := files.Archive(ctx, []domain.ArchiveEntry{entry})
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(archive)
	_ = archive.Close()
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil || len(reader.File) != 1 {
		t.Fatal("Recovered archive invalid")
	}
	z, err := reader.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(z)
	_ = z.Close()
	if err != nil || !bytes.Equal(actual, phone) {
		t.Fatal("Recovered archive bytes differ")
	}
	assertRecoveryTempEmpty(t, temp)
	archive, err = files.Archive(ctx, []domain.ArchiveEntry{entry})
	if err != nil {
		t.Fatal(err)
	}
	_ = archive.Close()
	assertRecoveryTempEmpty(t, temp)
	var bad []byte
	for _, c := range fixture.Cases {
		if c.Label == "jpg-checksum" {
			bad, _ = base64.StdEncoding.DecodeString(c.Recipe)
		}
	}
	if bad == nil {
		t.Fatal("Frozen checksum failure missing")
	}
	_, err = files.Archive(ctx, []domain.ArchiveEntry{entry, {Path: path, Name: "bad.jpg", BackupMetadata: bad}})
	if err == nil {
		t.Fatal("Invalid second original did not fail before ZIP response")
	}
	assertRecoveryTempEmpty(t, temp)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, _, err = files.OpenRecoveredMedia(canceled, path, recipe); err == nil {
		t.Fatal("Canceled recovery accepted")
	}
	assertRecoveryTempEmpty(t, temp)
	link := filepath.Join(location, "link.jpg")
	if err = os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = files.OpenRecoveredMedia(ctx, link, recipe); err == nil {
		t.Fatal("Symlink recovery source accepted")
	}
	assertRecoveryTempEmpty(t, temp)
	unchanged, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(unchanged, source) {
		t.Fatal("Recovery changed original source")
	}
}

// assertRecoveryTempEmpty 等待异步ZIP关闭在bounded时间内清理本测试独占temp，不读取其他任务目录。
func assertRecoveryTempEmpty(t *testing.T, temp string) {
	t.Helper()
	end := time.Now().Add(time.Second)
	for {
		entries, err := os.ReadDir(temp)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) == 0 {
			return
		}
		if time.Now().After(end) {
			t.Fatal("Recovered temporary file leaked")
		}
		time.Sleep(time.Millisecond)
	}
}
