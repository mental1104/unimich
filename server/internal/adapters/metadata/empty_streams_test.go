package metadata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIngestRequiresExplicitZeroStreams(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		empty      bool
	}{
		{"empty", "[FORMAT]\nnb_streams=0\nformat_name=mov,mp4\n[/FORMAT]", true},
		{"missing", "[FORMAT]\nformat_name=mov,mp4\n[/FORMAT]", false},
		{"unknown", "[FORMAT]\nnb_streams=0\n[/FORMAT]", false},
		{"subtitle", "[STREAM]\ncodec_type=subtitle\n[/STREAM]\n[FORMAT]\nnb_streams=1\nformat_name=mov\n[/FORMAT]", false},
		{"inconsistent", "[STREAM]\ncodec_type=data\n[/STREAM]\n[FORMAT]\nnb_streams=0\nformat_name=mov\n[/FORMAT]", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tool := filepath.Join(t.TempDir(), "probe")
			if err := os.WriteFile(tool, []byte("#!/bin/sh\ncat <<'PROBE'\n"+tt.body+"\nPROBE\n"), 0700); err != nil {
				t.Fatal(err)
			}
			info, err := NewWorkerMetadataProbe(tool).ProbeWorkerMetadata(t.Context(), "synthetic.mp4", false)
			if err != nil || info.Format.NoMediaStreams != tt.empty {
				t.Fatalf("unexpected classification %v %v", info.Format.NoMediaStreams, err)
			}
		})
	}
}
