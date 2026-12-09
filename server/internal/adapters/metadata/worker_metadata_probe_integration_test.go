package metadata

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"reflect"
	"testing"
	"time"
)

// TestWorkerMetadataProbeAgainstTypeScript 比较真实ffprobe完整流/格式/packet/CFR，缺失与损坏文件须同样失败。
func TestWorkerMetadataProbeAgainstTypeScript(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_METADATA_PROBE_TEST") != "isolated" {
		t.Skip("Run isolated metadata probe harness")
	}
	raw, err := os.ReadFile("/tmp/worker-metadata-probe-original.json")
	if err != nil {
		t.Fatal(err)
	}
	type probeCase struct {
		Name        string                         `json:"name"`
		Path        string                         `json:"path"`
		CountFrames bool                           `json:"countFrames"`
		Info        *ports.WorkerMetadataVideoInfo `json:"info"`
		Packets     *ports.WorkerMetadataPackets   `json:"packets"`
		Failed      bool                           `json:"failed"`
	}
	var reference struct{ Cases []probeCase }
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 20 {
		t.Fatalf("Incomplete metadata probe reference: %d", len(reference.Cases))
	}
	probe := NewWorkerMetadataProbe("/usr/bin/ffprobe")
	results := make([]probeCase, 0, len(reference.Cases))
	canonical := func(value any) any {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var result any
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	for _, want := range reference.Cases {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		actual := probeCase{Name: want.Name, Path: want.Path, CountFrames: want.CountFrames}
		info, err := probe.ProbeWorkerMetadata(ctx, want.Path, want.CountFrames)
		if err == nil {
			actual.Info = &info
			if len(info.VideoStreams) > 0 && info.VideoStreams[0].TimeBase != nil {
				video := info.VideoStreams[0]
				actual.Packets, err = probe.ProbeWorkerMetadataPackets(ctx, want.Path, video.Index, video.TimeBase, video.Duration)
			}
		}
		cancel()
		actual.Failed = err != nil
		if !reflect.DeepEqual(canonical(actual), canonical(want)) {
			got, _ := json.Marshal(actual)
			expected, _ := json.Marshal(want)
			t.Fatalf("Probe %s count=%v got=%s want=%s", want.Name, want.CountFrames, got, expected)
		}
		results = append(results, actual)
		t.Logf("Matched real media %s countFrames=%v", want.Name, want.CountFrames)
	}
	raw, err = json.Marshal(results)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/tmp/worker-metadata-probe-go.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
}
