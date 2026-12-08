package application

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// proofTestStore 只提供挑战所需的旧上传门禁，其他业务写入必须由真实 HTTP 验收覆盖。
type proofTestStore struct{ ports.MediaStore }

// BackupUploadGate 在测试 ctx 下返回未暂停状态，不查询任何文件是否存在。
func (*proofTestStore) BackupUploadGate(ctx context.Context, id string) (domain.BackupUploadGate, error) {
	return domain.BackupUploadGate{}, ctx.Err()
}

// proofTestFiles 为验证阶段创建真实专属暂存文件；不伪造完整文件摘要。
type proofTestFiles struct {
	ports.UploadFiles
	root string
}

// Stage 把 reader 写入 root，返回真实 SHA-1/大小；ctx 已取消或读取失败时精确清理。
func (s *proofTestFiles) Stage(ctx context.Context, owner, name, extension, kind string, reader io.Reader) (domain.StagedMedia, error) {
	file, err := os.CreateTemp(s.root, "proof-")
	if err != nil {
		return domain.StagedMedia{}, err
	}
	hash := sha1.New()
	size, err := io.Copy(io.MultiWriter(file, hash), reader)
	_ = file.Close()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return domain.StagedMedia{}, err
	}
	return domain.StagedMedia{Path: file.Name(), Name: name, Type: kind, Size: size, Hash: hash.Sum(nil)}, nil
}

// Discard 在 ctx 下只删除本次测试实际创建的 file。
func (s *proofTestFiles) Discard(ctx context.Context, file domain.StagedMedia) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := os.Remove(file.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// proofTestSources 用完整摘要选择测试候选并统计读取，支持可取消延迟，不返回来源身份。
type proofTestSources struct {
	data  []byte
	delay time.Duration
	reads atomic.Int64
}

// PossessionSource 在 ctx 下模拟内部读取；未知摘要返回 nil，延迟场景响应取消。
func (s *proofTestSources) PossessionSource(ctx context.Context, digest []byte, size int64) (io.ReadCloser, error) {
	s.reads.Add(1)
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	actual := sha256.Sum256(s.data)
	if size != int64(len(s.data)) || !bytes.Equal(actual[:], digest) {
		return nil, nil
	}
	return io.NopCloser(bytes.NewReader(s.data)), nil
}

// TestContentProofRequiresWholeFile 验证新鲜 nonce 必须作用于完整字节，已知 SHA-256 不能冒充文件。
func TestContentProofRequiresWholeFile(t *testing.T) {
	ctx := context.Background()
	data := bytes.Repeat([]byte("synthetic secret file bytes"), 100)
	files := &proofTestFiles{root: t.TempDir()}
	sources := &proofTestSources{data: data}
	media := NewMedia(&proofTestStore{}, files, nil, nil, nil)
	service := NewContentProofs(ctx, media, sources)
	defer service.Close()
	actor := domain.Actor{User: domain.User{ID: "test-owner"}}
	digest := sha256.Sum256(data)
	challenge, err := service.Issue(ctx, actor, hex.EncodeToString(digest[:]), int64(len(data)), "fixture.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if sources.reads.Load() != 0 {
		t.Fatal("Challenge issuance queried file existence")
	}
	service.mu.Lock()
	state := service.challenges[challenge.ID]
	service.mu.Unlock()
	mac := hmac.New(sha256.New, state.nonce)
	_, _ = mac.Write(digest[:])
	if file := service.verify(ctx, actor, state, mac.Sum(nil)); file != nil {
		t.Fatal("Public hash accepted as possession")
	}
	mac = hmac.New(sha256.New, state.nonce)
	_, _ = mac.Write(data)
	file := service.verify(ctx, actor, state, mac.Sum(nil))
	if file == nil {
		t.Fatal("Actual possession rejected")
	}
	actual, err := os.ReadFile(file.Path)
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatal("Verified staged bytes differ")
	}
	if err = media.Discard(*file); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(files.root); len(entries) != 0 {
		t.Fatal("Proof temporary file leaked")
	}
}

// TestContentProofNeutralFallback 核验已知摘要错误证明、未知摘要和重放均返回相同普通上传结果及最小窗口。
func TestContentProofNeutralFallback(t *testing.T) {
	ctx := context.Background()
	files := &proofTestFiles{root: t.TempDir()}
	sources := &proofTestSources{data: []byte("known synthetic content")}
	service := NewContentProofs(ctx, NewMedia(&proofTestStore{}, files, nil, nil, nil), sources)
	defer service.Close()
	actor := domain.Actor{User: domain.User{ID: "proof-owner"}}
	digest := sha256.Sum256(sources.data)
	for _, hash := range []string{hex.EncodeToString(digest[:]), hex.EncodeToString(bytes.Repeat([]byte{7}, 32))} {
		challenge, err := service.Issue(ctx, actor, hash, int64(len(sources.data)), "sample.jpg")
		if err != nil {
			t.Fatal(err)
		}
		for attempt := 0; attempt < 2; attempt++ {
			before := time.Now()
			result, err := service.Complete(ctx, actor, challenge.ID, hex.EncodeToString(make([]byte, 32)), time.Now(), time.Now(), false, false, nil)
			if err != nil || result != nil {
				t.Fatal("Unverified request disclosed content")
			}
			if time.Since(before) < contentProofWindow-10*time.Millisecond {
				t.Fatal("Fallback bypassed neutral response window")
			}
		}
	}
	if sources.reads.Load() != 2 {
		t.Fatal("Replayed challenge queried content")
	}
	if entries, _ := os.ReadDir(files.root); len(entries) != 0 {
		t.Fatal("Rejected proof retained a file")
	}
}

// TestContentProofCancellation 验证超时/取消不发布资产、不遗留临时文件，并且不读取其他账号的挑战。
func TestContentProofCancellation(t *testing.T) {
	ctx := context.Background()
	files := &proofTestFiles{root: t.TempDir()}
	sources := &proofTestSources{data: []byte("content"), delay: time.Second}
	service := NewContentProofs(ctx, NewMedia(&proofTestStore{}, files, nil, nil, nil), sources)
	actor := domain.Actor{User: domain.User{ID: "owner"}}
	digest := sha256.Sum256(sources.data)
	challenge, err := service.Issue(ctx, actor, hex.EncodeToString(digest[:]), int64(len(sources.data)), "file.jpg")
	if err != nil {
		t.Fatal(err)
	}
	other := domain.Actor{User: domain.User{ID: "other"}}
	if value, err := service.Complete(ctx, other, challenge.ID, hex.EncodeToString(make([]byte, 32)), time.Now(), time.Now(), false, false, nil); err != nil || value != nil {
		t.Fatal("Foreign challenge accepted")
	}
	if sources.reads.Load() != 0 {
		t.Fatal("Foreign challenge read source")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = service.Complete(canceled, actor, challenge.ID, hex.EncodeToString(make([]byte, 32)), time.Now(), time.Now(), false, false, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("Canceled proof accepted")
	}
	service.Close()
	if entries, _ := os.ReadDir(files.root); len(entries) != 0 {
		t.Fatal("Canceled proof leaked files")
	}
}
