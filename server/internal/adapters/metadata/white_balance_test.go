package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/mental1104/immich/server/internal/ports"
)

type wbReader struct {
	ports.WorkerMetadataRawExifReader
}

func (wbReader) ReadWorkerMetadataRaw(_ context.Context, path string, _ bool) (ports.WorkerMetadataRawExif, error) {
	var v ports.WorkerMetadataRawExif
	switch path {
	case "source.jpg":
		return v, json.Unmarshal([]byte(`{"FileType":"JPEG","WhiteBalance":"Auto1","ColorTemperatureAuto":5620,"WhiteBalanceFineTune":"2 -1"}`), &v.Tags)
	case "edit.xmp":
		return v, json.Unmarshal([]byte(`{"FileType":"XMP","WhiteBalance":"Sunny","ColorTemperatureAuto":8000}`), &v.Tags)
	case "no-tags.jpg":
		return v, json.Unmarshal([]byte(`{"FileType":"JPEG"}`), &v.Tags)
	default:
		return v, errors.New("unreadable")
	}
}
func TestWhiteBalanceFromOriginalOnly(t *testing.T) {
	reader := NewWorkerMetadataReader(wbReader{}, nil, nil)
	for _, path := range []string{"source.jpg", "missing.jpg", "no-tags.jpg"} {
		result, e := reader.ReadWorkerMetadata(t.Context(), ports.WorkerMetadataReadAsset{Type: "IMAGE", OriginalPath: path, Files: []ports.WorkerMetadataReadFile{{Type: "sidecar", Path: "edit.xmp"}}})
		if e != nil || result.Parsed.Tags["WhiteBalance"] != "Sunny" || result.WhiteBalanceRead != (path != "missing.jpg") {
			t.Fatalf("%s %v %v", path, result, e)
		}
		wb := result.WhiteBalance
		if path == "source.jpg" {
			if wb == nil || wb.Mode != "Auto1" || wb.Temperature != 5620 || wb.FineTune != "+2 / -1" {
				t.Fatal(wb)
			}
		} else if wb != nil {
			t.Fatal("unexpected sidecar value", wb)
		}
	}
}
