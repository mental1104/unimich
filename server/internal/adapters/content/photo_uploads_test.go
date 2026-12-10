package content

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"testing"
)

// TestPhotoSelectionPreservesVideos 验证临时门禁不需要数据库即可把视频交回原上传路径。
// t 同时确认照片进入严格门禁、持有证明不被提前开放，防止媒体分支误选。
func TestPhotoSelectionPreservesVideos(t *testing.T) {
	gate := NewPhotoUploads(nil, nil)
	for _, kind := range []string{"VIDEO", "SIDECAR", ""} {
		selected, err := gate.ReadyFor(context.Background(), domain.StagedMedia{Type: kind})
		if err != nil || selected {
			t.Fatal("Non-photo selected content upload")
		}
		binding, release, err := gate.Prepare(context.Background(), domain.StagedMedia{Type: kind})
		if err != nil || binding != nil || release == nil {
			t.Fatal("Non-photo touched photo catalog")
		}
		if err = release(); err != nil {
			t.Fatal(err)
		}
	}
	selected, err := gate.ReadyFor(context.Background(), domain.StagedMedia{Type: "IMAGE"})
	if err != nil || !selected {
		t.Fatal("Photo bypassed strict gate")
	}
	ready, err := gate.Ready(context.Background())
	if err != nil || ready {
		t.Fatal("Unscoped proof capability enabled")
	}
}
