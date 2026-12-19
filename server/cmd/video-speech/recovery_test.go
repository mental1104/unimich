package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestUsableAudio(t *testing.T) {
	for _, tc := range []struct {
		duration, raw, fixed int64
		want                 bool
	}{
		{19840, 19776, 19840, true}, {19840, 19776, 19776, false}, {1000, 950, 1000, false}, {60000, 59400, 60000, false}, {1000, 0, 1000, false}, {0, 0, 0, false}, {1000, 1000, 1300, false},
	} {
		if usableAudio(tc.duration*32, tc.raw*32, tc.fixed*32) != tc.want {
			t.Fatal(tc)
		}
	}
}
func TestRecoverContainer(t *testing.T) {
	if os.Getenv("SPEECH_SMOKE") != "1" {
		t.Skip("requires speech image")
	}
	dir := t.TempDir()
	for _, tc := range []struct {
		name, drop string
		ok         bool
	}{{"small", "0.06", true}, {"large", "0.6", false}} {
		path := filepath.Join(dir, tc.name+".m4a")
		if err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=10", "-af", "aselect='not(between(t,4,4+"+tc.drop+"))'", "-c:a", "aac", path).Run(); err != nil {
			t.Fatal(err)
		}
		out := path + ".wav"
		if err := recoverAudio(t.Context(), path, out); (err == nil) != tc.ok {
			t.Fatal(tc.name, err)
		}
		if _, err := os.Stat(out); (err == nil) != tc.ok {
			t.Fatal(tc.name, err)
		}
	}
}
