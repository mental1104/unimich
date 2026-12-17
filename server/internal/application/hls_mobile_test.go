package application

import (
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
	"testing"
)

func TestMobileHLSPlaylist(t *testing.T) {
	s, err := NewHLS(nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	settings := hlsSettings{Enabled: true, VideoCodecs: []string{"h264", "hevc"}, Resolutions: []int{480}}
	a := domain.HLSStream{Width: 3840, Height: 2160, TimeBase: 1000, PacketCount: 120, TotalDuration: 2000, OutputFrames: 120}
	playlist := func(config hlsSettings) string {
		t.Helper()
		body, err := s.mainPlaylist("session", "", a, config, false)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	standard := playlist(settings)
	hd := playlist(mobileHLSSettings(settings, a))
	if strings.Count(hd, "#EXT-X-STREAM-INF") != 2 || !strings.Contains(hd, "RESOLUTION=1920x1080") || !strings.Contains(hd, "RESOLUTION=1280x720") || strings.Index(hd, "/7/playlist") < 0 || strings.Index(hd, "/7/playlist") > strings.Index(hd, "/4/playlist") {
		t.Fatal(hd)
	}
	if standard != playlist(settings) || strings.Contains(standard, "x720") || !strings.Contains(standard, "852x480") {
		t.Fatal(standard)
	}
	a.Rotation = -90
	if !strings.Contains(playlist(mobileHLSSettings(settings, a)), "RESOLUTION=1080x1920") {
		t.Fatal("portrait")
	}
	a.Width, a.Height = 1280, 720
	hd = playlist(mobileHLSSettings(settings, a))
	if strings.Count(hd, "#EXT-X-STREAM-INF") != 1 || !strings.Contains(hd, "RESOLUTION=720x1280") {
		t.Fatal(hd)
	}
	a.Height = 480
	if playlist(mobileHLSSettings(settings, a)) != playlist(settings) {
		t.Fatal("low resolution source")
	}
	a.Height = 720
	settings.VideoCodecs = []string{"h264"}
	if !strings.Contains(playlist(mobileHLSSettings(settings, a)), "/5/playlist") {
		t.Fatal("missing AVC fallback")
	}
}
