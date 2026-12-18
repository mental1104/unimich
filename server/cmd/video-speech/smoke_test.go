package main

import (
	"os"
	"os/exec"
	"testing"
)

// 在已安装模型的隔离容器内使用 whisper.cpp 自带样本，不接触生产字幕目录。
func TestSpeechContainer(t *testing.T) {
	if os.Getenv("SPEECH_SMOKE") != "1" {
		t.Skip("requires speech image")
	}
	for _, tc := range []struct{ name, input, state string }{
		{"speech", "/app/samples/jfk.wav", "subtitles"},
		{"silence", "anullsrc=r=16000:cl=mono", "noSpeech"},
		{"tone", "sine=frequency=440", "noSpeech"},
		{"noAudio", "color=size=32x32", "noAudio"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := tc.input
			if tc.name != "speech" {
				file = t.TempDir() + "/fixture.mkv"
				if err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", tc.input, "-t", "10", file).Run(); err != nil {
					t.Fatal(err)
				}
			}
			r, err := process(t.Context(), asset{path: file}, false)
			if err != nil || r.State != tc.state {
				t.Fatalf("state=%s err=%v", r.State, err)
			}
			if tc.name == "speech" && (len(r.Cues) == 0 || r.Language != "en" || len(r.srt()) == 0) {
				t.Fatal("missing English subtitles")
			}
		})
	}
}
