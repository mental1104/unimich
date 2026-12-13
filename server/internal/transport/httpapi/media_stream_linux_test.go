package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// 仅模拟唯一键和派发；multipart、文件暂存、摘要和回收使用实际实现。
type streamStore struct {
	ports.MediaStore
	mu    sync.Mutex
	saved *domain.StagedMedia
}

func (*streamStore) BackupUploadGate(context.Context, string) (domain.BackupUploadGate, error) {
	return domain.BackupUploadGate{}, nil
}
func (*streamStore) BackupUploadTarget(context.Context, string) (*domain.BackupUploadTarget, error) {
	return nil, nil
}
func (s *streamStore) UploadDuplicate(_ context.Context, _ string, hash []byte) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saved != nil && bytes.Equal(hash, s.saved.Hash) {
		return "id", nil
	}
	return "", ports.ErrNotFound
}
func (s *streamStore) CreateMedia(_ context.Context, _ string, m domain.MediaCreate) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saved != nil {
		return "", ports.ErrMediaDuplicate
	}
	s.saved = &m.File
	return "id", nil
}
func (*streamStore) ExtractMetadata(context.Context, string, string) (string, error) {
	return "job", nil
}
func (*streamStore) Trigger(context.Context, string, string, string) error { return nil }

func TestStreamingBackup(t *testing.T) {
	dir := t.TempDir()
	files, err := storage.NewMediaFiles(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	store := &streamStore{}
	srv := Server{media: application.NewMedia(store, files, store, store, nil)}
	var actor domain.Actor
	actor.User.ID = "00000000-0000-4000-8000-000000000001"
	data := bytes.Repeat([]byte("chunk"), 500001)
	digest := sha256.Sum256(data)
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for _, field := range []string{"fileCreatedAt", "fileModifiedAt"} {
		if err = w.WriteField(field, "2026-01-01T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	part, err := w.CreateFormFile("assetData", "synthetic.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	upload := func(claim string, cut int) int {
		r := httptest.NewRequest("POST", "/api/assets", bytes.NewReader(body.Bytes()[:body.Len()-cut]))
		r.Header.Set("Content-Type", w.FormDataContentType())
		if claim != "" {
			r.Header.Set("X-Unimich-SHA256", claim)
		}
		response := httptest.NewRecorder()
		if err := srv.uploadMedia(response, r, actor); err != nil {
			return 0
		}
		return response.Code
	}
	count := func() int {
		paths, _ := filepath.Glob(filepath.Join(dir, "upload", "*", "*", "*", "*"))
		return len(paths)
	}
	if upload(fmt.Sprintf("%064x", 0), 0) != 0 || upload("", 1000) != 0 || count() != 0 {
		t.Fatal("invalid upload retained")
	}
	results := make(chan int, 8)
	for range 8 {
		go func() { results <- upload("", 0) }()
	}
	codes := map[int]int{}
	for range 8 {
		codes[<-results]++
	}
	if codes[201] != 1 || codes[200] != 7 || upload(fmt.Sprintf("%x", digest), 0) != 200 || count() != 1 || !bytes.Equal(store.saved.Evidence.FileSHA256, digest[:]) {
		t.Fatalf("statuses=%v files=%d", codes, count())
	}
}
