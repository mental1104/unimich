package application

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// TestReleaseNotificationOriginalSemver 重放冻结原semver/DTO实际工件；比较完整JSON而不只比较是否有新版本。
func TestReleaseNotificationOriginalSemver(t *testing.T) {
	data, err := os.ReadFile("testdata-release-reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Cases []struct {
			Channel  string          `json:"channel"`
			Version  string          `json:"releaseVersion"`
			Accepted bool            `json:"accepted"`
			Value    json.RawMessage `json:"value"`
		} `json:"cases"`
	}
	if err = json.Unmarshal(data, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 72 {
		t.Fatal("incomplete source reference")
	}
	for _, sample := range reference.Cases {
		metadata := map[string]json.RawMessage{"checkedAt": json.RawMessage(`"1970-01-02T00:00:00.000Z"`)}
		metadata["releaseVersion"], _ = json.Marshal(sample.Version)
		value, err := releaseEvent(sample.Channel, metadata)
		if (err == nil) != sample.Accepted {
			t.Errorf("acceptance differs for %q/%s", sample.Version, sample.Channel)
			continue
		}
		if err != nil {
			continue
		}
		got, _ := json.Marshal(value)
		var a, b any
		_ = json.Unmarshal(got, &a)
		_ = json.Unmarshal(sample.Value, &b)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("release notification differs for %q/%s: got %s; want %s", sample.Version, sample.Channel, got, sample.Value)
		}
	}
}
