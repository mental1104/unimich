package application

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/mental1104/immich/server/internal/ports"
)

func TestWorkerMetadataStreamBitrate(t *testing.T) {
	format, codec, audioCodec, base := "mov", "prores", "aac", 600.0
	for _, tc := range []struct {
		name string
		rate float64
	}{
		{"unknown", 0},
		{"regular", 125000123},
		{"limit", math.MaxInt32},
		{"above limit", math.MaxInt32 + 1},
		{"high rate ProRes", 3200000123},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := ports.WorkerMetadataReadResult{
				Format: &ports.WorkerMetadataVideoFormat{FormatName: &format, FormatLongName: &format},
				Video:  &ports.WorkerMetadataVideoStream{CodecName: &codec, TimeBase: &base, Bitrate: tc.rate, FrameCount: 120},
				Audio:  &ports.WorkerMetadataAudioStream{CodecName: &audioCodec, Bitrate: 128000},
			}
			audio, video, _, err := workerMetadataStreams("test", input)
			if err != nil {
				t.Fatal(err)
			}
			var track struct {
				Bitrate    int64
				FrameCount int32
				CodecName  string
			}
			if err := json.Unmarshal(video, &track); err != nil {
				t.Fatal(err)
			}
			if float64(track.Bitrate) != tc.rate || track.FrameCount != 120 || track.CodecName != codec || input.Video.Bitrate != tc.rate {
				t.Fatalf("unexpected video projection: %+v", track)
			}
			var sound struct{ Bitrate int32 }
			if err := json.Unmarshal(audio, &sound); err != nil || sound.Bitrate != 128000 {
				t.Fatalf("unexpected audio projection: %+v, %v", sound, err)
			}
		})
	}
}
