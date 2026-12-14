package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/mental1104/immich/server/internal/ports"
)

func TestPhotographyCheckpoint(t *testing.T) {
	p := tracker{path: filepath.Join(t.TempDir(), "photography.json")}
	p.Available, p.Device, p.Total, p.BatchSize = true, "mac", 8, 3
	p.record(0)
	p.record(1)
	p.record(3)
	p.flush("publishing")
	var got ports.PhotographyProgress
	data, err := os.ReadFile(p.path)
	if err != nil || json.Unmarshal(data, &got) != nil || !got.Valid() || got.Phase != "publishing" || got.Completed != 1 || got.Deferred != 1 || got.Failed != 1 || got.BatchDone != 3 {
		t.Fatalf("bad snapshot %+v %v", got, err)
	}
	p.record(0)
	p.flush("idle")
	next, err := os.ReadFile(p.path)
	if err != nil || string(data) != string(next) {
		t.Fatal("invalid progress overwrote last snapshot")
	}
}
