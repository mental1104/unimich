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

func TestAppleScreenshotPixelSizes(t *testing.T) {
	for _, s := range []string{`["1179x2556:rotate","tall-portrait"]`, `["123x456"]`, `[]`, `["0x23"]`, `["1x-2"]`, `["1x2:bad"]`, `["1234567x1"]`, `["1x2) OR true"]`, `null`} {
		valid := s == `["1179x2556:rotate","tall-portrait"]` || s == `["123x456"]`
		_, pe := presetConditions(json.RawMessage(`{"pixelSizes":` + s + `}`))
		_, se := parseSearchBranch(json.RawMessage(`{"forkPixelSize":{"in":`+s+`}}`), true)
		if (pe == nil) != valid || (se == nil) != valid {
			t.Fatalf("%s: preset=%v search=%v", s, pe, se)
		}
	}
}
