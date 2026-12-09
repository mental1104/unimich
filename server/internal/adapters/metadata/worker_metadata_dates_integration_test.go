package metadata

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"reflect"
	"testing"
)

// TestWorkerMetadataDatesAgainstTypeScript 对t中的真实原始ExifTool标签及解析边界输入调用原生归一化，并与原ReadTask业务投影比较。
func TestWorkerMetadataDatesAgainstTypeScript(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_METADATA_DATES_TEST") != "isolated" {
		t.Skip("Run isolated metadata dates harness")
	}
	raw, e := os.ReadFile("/tmp/worker-metadata-dates-original.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		IndexPath, DataPath string
		Cases               []struct {
			Name string
			Tags map[string]json.RawMessage
			Want json.RawMessage
		}
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	geo, e := NewWorkerMetadataGeoTZ(fixture.IndexPath, fixture.DataPath)
	if e != nil {
		t.Fatal(e)
	}
	results := []any{}
	for _, c := range fixture.Cases {
		actual, e := NormalizeWorkerMetadataTags(ports.WorkerMetadataRawExif{Tags: c.Tags}, geo)
		if e != nil {
			t.Fatal(e)
		}
		dates := map[string]any{}
		for _, key := range []string{"SubSecDateTimeOriginal", "SubSecCreateDate", "DateTimeOriginal", "CreationDate", "CreateDate", "MediaCreateDate", "DateTimeCreated", "GPSDateTime", "DateTimeUTC", "SonyDateTime2", "SourceImageCreateTime"} {
			if date, ok := actual.Dates[key]; ok {
				dates[key] = map[string]any{"raw": date.Raw, "value": date.Value.UTC().Format("2006-01-02T15:04:05.000Z"), "zone": date.Zone, "hasZone": date.HasZone}
			}
		}
		gps := map[string]any{}
		for _, key := range []string{"GPSLatitude", "GPSLongitude", "GPSLatitudeRef", "GPSLongitudeRef"} {
			if value, ok := actual.Tags[key]; ok {
				gps[key] = value
			}
		}
		sample := map[string]any{}
		for _, key := range []string{"ImageDescription", "RegionInfo", "TagsList", "invalidUtf8Bytes"} {
			if value, ok := actual.Tags[key]; ok {
				sample[key] = value
			}
		}
		value := map[string]any{"sample": sample, "zone": actual.Zone, "zoneSource": actual.ZoneSource, "dates": dates, "gps": gps, "errors": actual.Errors, "warnings": actual.Warnings}
		encoded, e := json.Marshal(value)
		if e != nil {
			t.Fatal(e)
		}
		var got, want any
		if e = json.Unmarshal(encoded, &got); e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(c.Want, &want); e != nil {
			t.Fatal(e)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s got=%s want=%s", c.Name, encoded, c.Want)
		}
		results = append(results, value)
	}
	if t.Failed() {
		return
	}
	encoded, e := json.Marshal(results)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile("/tmp/worker-metadata-dates-go.json", encoded, 0600); e != nil {
		t.Fatal(e)
	}
	t.Logf("Matched %d original ReadTask metadata date/GPS projections", len(fixture.Cases))
}
