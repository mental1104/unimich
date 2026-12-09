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

// TestWorkerMetadataReaderAgainstTypeScript 对t中的实际工具合并结果比较完整业务投影，并保存结果供独立Node回读。
func TestWorkerMetadataReaderAgainstTypeScript(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_METADATA_READER_TEST") != "isolated" {
		t.Skip("Run isolated metadata reader harness")
	}
	raw, e := os.ReadFile("/tmp/worker-metadata-reader-original.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Binary, IndexPath, DataPath string
		Cases                       []struct {
			Name   string
			Asset  ports.WorkerMetadataReadAsset
			Want   json.RawMessage
			Failed bool
		}
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	geo, e := NewWorkerMetadataGeoTZ(fixture.IndexPath, fixture.DataPath)
	if e != nil {
		t.Fatal(e)
	}
	exif, e := NewWorkerMetadataExif(fixture.Binary)
	if e != nil {
		t.Fatal(e)
	}
	reader := NewWorkerMetadataReader(exif, NewWorkerMetadataProbe("/usr/bin/ffprobe"), geo)
	results := []any{}
	for _, c := range fixture.Cases {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		actual, e := reader.ReadWorkerMetadata(ctx, c.Asset)
		cancel()
		var value any
		if e == nil {
			tags, dates := map[string]any{}, map[string]any{}
			for _, key := range []string{"Duration", "Orientation", "ImageWidth", "ImageHeight", "Make", "Model", "Rating", "TagsList", "GPSLatitude", "GPSLongitude", "ImageDescription", "ContentIdentifier", "RegionInfo"} {
				if v, ok := actual.Parsed.Tags[key]; ok {
					tags[key] = v
				}
			}
			for _, key := range []string{"SubSecDateTimeOriginal", "SubSecCreateDate", "DateTimeOriginal", "CreationDate", "CreateDate", "MediaCreateDate", "DateTimeCreated", "GPSDateTime", "DateTimeUTC", "SonyDateTime2", "SourceImageCreateTime"} {
				if date, ok := actual.Parsed.Dates[key]; ok {
					dates[key] = map[string]any{"raw": date.Raw, "value": date.Value.UTC().Format("2006-01-02T15:04:05.000Z"), "zone": date.Zone, "hasZone": date.HasZone}
				}
			}
			value = map[string]any{"tags": tags, "dates": dates, "errors": actual.Parsed.Errors, "warnings": actual.Parsed.Warnings, "zone": actual.Parsed.Zone, "zoneSource": actual.Parsed.ZoneSource, "audio": actual.Audio, "video": actual.Video, "packets": actual.Packets, "format": actual.Format}
		}
		encoded, e2 := json.Marshal(value)
		if e2 != nil {
			t.Fatal(e2)
		}
		var got, want any
		if e2 = json.Unmarshal(encoded, &got); e2 != nil {
			t.Fatal(e2)
		}
		if e2 = json.Unmarshal(c.Want, &want); e2 != nil {
			t.Fatal(e2)
		}
		if (e != nil) != c.Failed || !reflect.DeepEqual(got, want) {
			t.Errorf("%s error=%v got=%s want=%s failed=%v", c.Name, e, encoded, c.Want, c.Failed)
		}
		results = append(results, map[string]any{"want": value, "failed": e != nil})
	}
	if t.Failed() {
		return
	}
	encoded, e := json.Marshal(results)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile("/tmp/worker-metadata-reader-go.json", encoded, 0600); e != nil {
		t.Fatal(e)
	}
	t.Logf("Matched %d actual metadata tool merges", len(fixture.Cases))
}
