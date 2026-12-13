package httpapi

import (
	"encoding/json"
	"testing"
)

func TestAppleScreenshotPreset(t *testing.T) {
	for id, flag := range map[string]string{"ipad-screenshot": "forkIpadScreenshot", "iphone-screenshot": "forkIphoneScreenshot"} {
		if _, err := presetConditions(json.RawMessage(`{"mediaType":"image","mediaCategory":"` + id + `"}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := parseSearchBranch(json.RawMessage(`{"`+flag+`":{"eq":true}}`), true); err != nil {
			t.Fatal(err)
		}
		if _, err := parseSearchBranch(json.RawMessage(`{"`+flag+`":{"eq":"true"}}`), true); err == nil {
			t.Fatal("accepted string flag")
		}
	}
}
