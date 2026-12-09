package metadata

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"
)

// TestWorkerMetadataRawExifAgainstTypeScript 仅验收真实ExifTool原始读取层，明确不把CLI JSON当完成日期/时区/业务提取。
func TestWorkerMetadataRawExifAgainstTypeScript(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_METADATA_EXIF_TEST") != "isolated" {
		t.Skip("Run isolated metadata ExifTool harness")
	}
	raw, err := os.ReadFile("/tmp/worker-metadata-exif-original.json")
	if err != nil {
		t.Fatal(err)
	}
	type exifCase struct {
		Name     string                     `json:"name"`
		Path     string                     `json:"path"`
		Video    bool                       `json:"video"`
		Args     []string                   `json:"args"`
		Tags     map[string]json.RawMessage `json:"tags"`
		Stderr   string                     `json:"stderr"`
		ExitCode int                        `json:"exitCode"`
		Failed   bool                       `json:"failed"`
	}
	var reference struct {
		Binary string
		Cases  []exifCase
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 6 {
		t.Fatal("Incomplete raw ExifTool reference")
	}
	reader, err := NewWorkerMetadataExif(reference.Binary)
	if err != nil {
		t.Fatal(err)
	}
	actual := []exifCase{}
	canonical := func(value any) any {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var value2 any
		if err := json.Unmarshal(raw, &value2); err != nil {
			t.Fatal(err)
		}
		return value2
	}
	for _, want := range reference.Cases {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		args, err := reader.WorkerMetadataReadArguments(want.Path, want.Video)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		result, err := reader.ReadWorkerMetadataRaw(ctx, want.Path, want.Video)
		cancel()
		if (err != nil) != want.Failed {
			t.Fatalf("Raw EXIF failure mismatch %s: %v", want.Name, err)
		}
		delete(result.Tags, "FileAccessDate")
		delete(result.Tags, "FileInodeChangeDate")
		row := exifCase{Name: want.Name, Path: want.Path, Video: want.Video, Args: args, Tags: result.Tags, Stderr: result.Stderr, ExitCode: result.ExitCode, Failed: err != nil}
		if !reflect.DeepEqual(canonical(row), canonical(want)) {
			got, _ := json.Marshal(row)
			expected, _ := json.Marshal(want)
			t.Fatalf("Raw EXIF %s got=%s want=%s", want.Name, got, expected)
		}
		actual = append(actual, row)
		t.Logf("Matched real raw EXIF %s", want.Name)
	}
	raw, err = json.Marshal(actual)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/tmp/worker-metadata-exif-go.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := reader.ReadWorkerMetadataRaw(ctx, reference.Cases[0].Path, false); err == nil {
		t.Fatal("Canceled ExifTool read succeeded")
	}
	if _, err := reader.WorkerMetadataReadArguments("/tmp/source\n-unsafe", false); err == nil {
		t.Fatal("Control-character path accepted")
	}
	if _, err := reader.ExtractWorkerMetadataBinary(context.Background(), reference.Cases[0].Path, "MotionPhotoVideo"); err == nil {
		t.Fatal("Missing binary tag accepted")
	}
}
