package application

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"testing"
)

type typedProofSources struct {
	proofTestSources
	enabled   map[string]bool
	requested string
}

func (s *typedProofSources) ReadyMedia(ctx context.Context, kind string) (bool, error) {
	return s.enabled[kind], ctx.Err()
}
func (s *typedProofSources) PossessionSourceFor(ctx context.Context, kind string, digest []byte, size int64) (io.ReadCloser, error) {
	s.requested = kind
	if !s.enabled[kind] {
		return nil, nil
	}
	return s.proofTestSources.PossessionSource(ctx, digest, size)
}

// TestContentProofMediaIndependence 验证图片、视频能力独立，关闭类型不能签发挑战或读取候选。
func TestContentProofMediaIndependence(t *testing.T) {
	ctx := context.Background()
	data := []byte("synthetic complete file")
	sources := &typedProofSources{proofTestSources: proofTestSources{data: data}, enabled: map[string]bool{"IMAGE": true}}
	media := NewMedia(&proofTestStore{}, &proofTestFiles{root: t.TempDir()}, nil, nil, nil)
	service := NewContentProofs(ctx, media, sources)
	defer service.Close()
	actor := domain.Actor{User: domain.User{ID: "owner"}}
	digest := sha256.Sum256(data)
	if ready, err := service.Enabled(ctx); err != nil || !ready {
		t.Fatal("Video gap disabled images", err)
	}
	if ready, err := service.MediaEnabled(ctx, "VIDEO"); err != nil || ready {
		t.Fatal("Video capability opened", err)
	}
	if _, err := service.Issue(ctx, actor, hex.EncodeToString(digest[:]), int64(len(data)), "sample.mp4"); err == nil {
		t.Fatal("Disabled video challenge issued")
	}
	challenge, err := service.Issue(ctx, actor, hex.EncodeToString(digest[:]), int64(len(data)), "sample.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if sources.reads.Load() != 0 {
		t.Fatal("Issuance queried existence")
	}
	service.mu.Lock()
	state := service.challenges[challenge.ID]
	service.mu.Unlock()
	mac := hmac.New(sha256.New, state.nonce)
	_, _ = mac.Write(data)
	staged := service.verify(ctx, actor, state, mac.Sum(nil))
	if staged == nil {
		t.Fatal("Image proof failed")
	}
	defer media.Discard(*staged)
	if sources.requested != "IMAGE" {
		t.Fatal("Candidate type was not bound to challenge")
	}
	sources.enabled = map[string]bool{"VIDEO": true}
	if ready, err := service.MediaEnabled(ctx, "IMAGE"); err != nil || ready {
		t.Fatal("Image gap enabled images", err)
	}
	if ready, err := service.MediaEnabled(ctx, "VIDEO"); err != nil || !ready {
		t.Fatal("Image gap disabled video", err)
	}
	if _, err = service.Issue(ctx, actor, hex.EncodeToString(digest[:]), int64(len(data)), "sample.mp4"); err != nil {
		t.Fatal("Video challenge blocked by images", err)
	}
}
