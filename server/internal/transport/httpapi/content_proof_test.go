package httpapi

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"net/http/httptest"
	"testing"
)

type capabilitySources struct{ photos, videos bool }

func (s capabilitySources) PossessionSource(context.Context, []byte, int64) (io.ReadCloser, error) {
	return nil, nil
}
func (s capabilitySources) ReadyMedia(ctx context.Context, kind string) (bool, error) {
	return kind == "IMAGE" && s.photos || kind == "VIDEO" && s.videos, ctx.Err()
}
func (s capabilitySources) PossessionSourceFor(context.Context, string, []byte, int64) (io.ReadCloser, error) {
	return nil, nil
}

// TestContentMediaCapabilities 保留旧enabled聚合字段，同时精确报告图片、视频各自能力。
func TestContentMediaCapabilities(t *testing.T) {
	for _, value := range []capabilitySources{{true, false}, {false, true}, {false, false}} {
		service := application.NewContentProofs(context.Background(), nil, value)
		server := &Server{contentProofs: service}
		response := httptest.NewRecorder()
		err := server.contentCapabilities(response, httptest.NewRequest("GET", "/api/fork/content/capabilities", nil), domain.Actor{})
		service.Close()
		if err != nil || response.Code != 200 {
			t.Fatal(err, response.Code)
		}
		var got struct {
			Enabled, Photos, Videos bool
			Protocol                int
		}
		if err = json.Unmarshal(response.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Photos != value.photos || got.Videos != value.videos || got.Enabled != (value.photos || value.videos) || got.Protocol != 1 {
			t.Fatal("Media capability mismatch", got)
		}
	}
}
