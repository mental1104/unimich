package metadata

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// TestWorkerMetadataGeoTZAgainstTypeScript 逐点对比冻结geo-tz全球/重叠/边界结果；错误亦需匹配，不近似地理边界。
func TestWorkerMetadataGeoTZAgainstTypeScript(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_METADATA_GEOTZ_TEST") != "isolated" {
		t.Skip("Run isolated geotz harness")
	}
	raw, e := os.ReadFile("/tmp/worker-metadata-geotz-original.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		IndexPath, DataPath string
		Cases               []struct {
			Lat, Lon float64
			Zones    []string
			Error    string
		}
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	reader, e := NewWorkerMetadataGeoTZ(fixture.IndexPath, fixture.DataPath)
	if e != nil {
		t.Fatal(e)
	}
	results := []any{}
	for i, c := range fixture.Cases {
		actual, e := reader.FindWorkerMetadataZones(c.Lat, c.Lon)
		message := ""
		if e != nil {
			message = e.Error()
		}
		results = append(results, map[string]any{"lat": c.Lat, "lon": c.Lon, "zones": actual, "error": message})
		if message != c.Error || !reflect.DeepEqual(actual, c.Zones) {
			t.Fatalf("point%d (%v,%v): %v %s want %v %s", i, c.Lat, c.Lon, actual, message, c.Zones, c.Error)
		}
	}
	encoded, e := json.Marshal(results)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile("/tmp/worker-metadata-geotz-go.json", encoded, 0600); e != nil {
		t.Fatal(e)
	}
	t.Logf("Exact geo-tz matched %d synthetic global/boundary points", len(fixture.Cases))
}
