package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
)

type fileNameLookup struct {
	calls int
	faces bool
}

func (f *fileNameLookup) ActiveFileNames(_ context.Context, ids []string, faces bool) (map[string]string, error) {
	f.calls++
	f.faces = faces
	return map[string]string{ids[0]: "/folder/拍摄.NEF"}, nil
}
func TestActiveFileResolution(t *testing.T) {
	const id = "d982c00c-2183-4027-a10a-ad58a0f55e8f"
	for _, tc := range []struct{ node, name, key string }{
		{"nikonPairing", "AssetStackNikonPair", "assetId"}, {"facialRecognition", "FacialRecognition", "id"}, {"timeline", "freeze-date", "id"}, {"metadataExtraction", "AssetExtractMetadata", "id"}, {"fingerprints", "PhoneFingerprint", "currentAssetId"},
	} {
		lookup := &fileNameLookup{}
		rows, err := resolveActiveFiles(t.Context(), tc.node, []ports.QueuedJob{
			{Name: tc.name, Data: []byte(`{"` + tc.key + `":"` + id + `"}`)},
			{Name: "PersonGenerateThumbnail", Data: []byte(`{"id":"` + id + `"}`)},
			{Name: tc.name, Data: []byte(`{}`)},
		}, lookup)
		if err != nil || lookup.calls != 1 || lookup.faces != (tc.node == "facialRecognition") || len(rows.Files) != 1 || rows.Files[0].Name != "拍摄.NEF" || rows.Unresolved != 2 {
			t.Fatalf("%s: %+v %v", tc.node, rows, err)
		}
	}
	if _, err := (&ManualJobs{}).ActiveFiles(t.Context(), "unknown"); err == nil {
		t.Fatal("unknown node accepted")
	}
}
func TestActiveFileBatch(t *testing.T) {
	jobs := []ports.QueuedJob{
		{Name: "LibrarySyncFiles", Data: []byte(`{"paths":["/private/a.jpg","/private/b.jpg"]}`)},
		{Name: "LibrarySyncFiles", Data: []byte(`{"paths":["/private/c.jpg"],"directoryWatch":{}}`)},
	}
	for node, want := range map[string]int{"library": 3, "watch": 1, "scan": 2} {
		rows, err := resolveActiveFiles(t.Context(), node, jobs, nil)
		if err != nil || len(rows.Files) != want || !rows.Files[0].Batch || len(rows.Files[0].Name) != 5 {
			t.Fatalf("%s: %+v %v", node, rows, err)
		}
	}
	var many []ports.QueuedJob
	for range 51 {
		many = append(many, jobs[0])
	}
	rows, err := resolveActiveFiles(t.Context(), "library", many, nil)
	if err != nil || !rows.Truncated || len(rows.Files) != 100 {
		t.Fatalf("limit: %+v %v", rows, err)
	}
}
