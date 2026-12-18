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
	if strings.Count(hd, "#EXT-X-STREAM-INF") != 3 || !strings.Contains(hd, "/21/playlist") || !strings.Contains(hd, "BANDWIDTH=1053000,RESOLUTION=852x480") || !strings.Contains(hd, "RESOLUTION=1920x1080") || !strings.Contains(hd, "RESOLUTION=1280x720") || strings.Index(hd, "/19/playlist") < 0 || strings.Index(hd, "/19/playlist") > strings.Index(hd, "/18/playlist") {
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
	if strings.Count(hd, "#EXT-X-STREAM-INF") != 2 || !strings.Contains(hd, "RESOLUTION=720x1280") {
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

func TestMobileHLSBudget(t *testing.T) {
	s, err := NewHLS(nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	lo, hi, old := 18, 19, 7
	if s.rejectPreviousVariant(&lo, &hi) || s.rejectPreviousVariant(&hi, &lo) || !s.rejectPreviousVariant(&hi, nil) || !s.rejectPreviousVariant(&old, &hi) {
		t.Fatal("switch isolation")
	}
	for i, want := range map[int]int{21: 780000, lo: 1650000, hi: 2800000, old: 4500000} {
		j := hlsEncode{variant: s.constants.Variants[i], count: 12, gop: 30, stream: domain.HLSStream{Width: 3840, Height: 2160}}
		if j.variant.Bitrate != want {
			t.Fatal(i, j.variant)
		}
		args := strings.Join(j.args(hlsSoftware), " ")
		if (i != old) != strings.Contains(args, "-maxrate") || (i != old) != strings.Contains(args, "-frames:v 240 ") {
			t.Fatal(i, args)
		}
	}
}

func TestMobileHLSLeavesStandardHDAlone(t *testing.T) {
	s, err := NewHLS(nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	asset := domain.HLSStream{Width: 1920, Height: 1080, TimeBase: 1000, PacketCount: 180, TotalDuration: 6000, OutputFrames: 180}
	settings := hlsSettings{Enabled: true, VideoCodecs: []string{"hevc"}, Resolutions: []int{720, 1080}}
	for _, tc := range []struct {
		mobile    bool
		low, high string
	}{{false, "3375000", "6075000"}, {true, "2227500", "3780000"}} {
		settings.mobileHD = tc.mobile
		body, err := s.mainPlaylist("session", "", asset, settings, false)
		if err != nil || strings.Count(body, "#EXT-X-STREAM-INF") != 2 || !strings.Contains(body, "BANDWIDTH="+tc.low+",RESOLUTION=1280x720") || !strings.Contains(body, "BANDWIDTH="+tc.high+",RESOLUTION=1920x1080") {
			t.Fatalf("mobile=%v err=%v body=%s", tc.mobile, err, body)
		}
	}
	j := hlsEncode{variant: mobileHEVC[1], count: 10, index: 8, gop: 30, stream: asset}
	if !strings.Contains(strings.Join(j.args(hlsFullQSV), " "), "-frames:v 60 ") {
		t.Fatal("tail exceeds source")
	}
	j.preview = true
	if j.batchSize() != 4 || strings.Contains(strings.Join(j.args(hlsSoftware), " "), "-maxrate") {
		t.Fatal("preview budget changed")
	}
}

func TestMobileHLSMasterRefreshKeepsPendingVariant(t *testing.T) {
	s, err := NewHLS(nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, index := range []int{18, 19, 20, 21} {
		s.track("mobile", &index)
		segment := 35
		s.sessions["mobile"].lastSegment = &segment
		state := s.track("mobile", nil)
		if state.lastVariant == nil || *state.lastVariant != index || state.lastSegment == nil || *state.lastSegment != segment {
			t.Fatal("refresh lost active selection")
		}
	}
}
