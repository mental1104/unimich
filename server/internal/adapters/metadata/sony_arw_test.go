package metadata

import (
	"context"
	"encoding/json"
	"maps"
	"testing"

	"github.com/mental1104/immich/server/internal/ports"
)

type sonyARWReader struct {
	ports.WorkerMetadataRawExifReader
	tags map[string]any
}

func (s sonyARWReader) ReadWorkerMetadataRaw(context.Context, string, bool) (ports.WorkerMetadataRawExif, error) {
	var raw ports.WorkerMetadataRawExif
	encoded, err := json.Marshal(s.tags)
	if err != nil {
		return raw, err
	}
	err = json.Unmarshal(encoded, &raw.Tags)
	return raw, err
}

func TestSonyARWVisibleSize(t *testing.T) {
	original := map[string]any{
		"Make": "SONY", "FileType": "ARW", "ImageSize": "6400x4400",
		"ImageWidth": 6400, "ImageHeight": 4400, "ExifImageWidth": 6000, "ExifImageHeight": 4000,
		"DefaultCropSize": "6000 4000", "Orientation": 6,
	}
	for _, tc := range []struct {
		change map[string]any
		want   string
	}{
		{nil, "6000x4000"},
		{map[string]any{"DefaultCropSize": nil}, "6400x4400"},
		{map[string]any{"DefaultCropSize": "6000 4000 1"}, "6400x4400"},
		{map[string]any{"ExifImageWidth": 6300}, "6400x4400"},
		{map[string]any{"ImageWidth": 5800}, "6400x4400"},
		{map[string]any{"Make": "Other"}, "6400x4400"},
		{map[string]any{"FileType": "JPEG"}, "6400x4400"},
	} {
		tags := maps.Clone(original)
		maps.Copy(tags, tc.change)
		r := NewWorkerMetadataReader(sonyARWReader{tags: tags}, nil, nil)
		out, err := r.ReadWorkerMetadata(t.Context(), ports.WorkerMetadataReadAsset{Type: "IMAGE", OriginalPath: "sample.ARW"})
		if err != nil || out.Parsed.Tags["ImageSize"] != tc.want || out.Parsed.Tags["Orientation"] != float64(6) {
			t.Fatalf("change %v: got %v, want %s, error %v", tc.change, out.Parsed.Tags["ImageSize"], tc.want, err)
		}
	}
}
