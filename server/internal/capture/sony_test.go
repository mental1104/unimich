package capture

import (
	"maps"
	"reflect"
	"testing"
)

func TestSonyIncrementalAndBackfill(t *testing.T) {
	flat := map[string]any{
		"Make": "SONY", "Model": "ILCE-7M5", "ImageWidth": 1100, "ImageHeight": 850,
		"WhiteBalance": "Auto", "ColorTemperature": "Auto", "WhiteBalanceFineTune": 7,
		"WBShiftAB_GM_Precise": "0.00 0.00", "WBShiftAB_GM": "1 -1",
		"FocusMode": "AF-C", "AFAreaMode": "Animal Eye Tracking", "AFAreaModeSetting": "Zone",
		"FocusLocation": "1000 800 330 440", "FocusLocation2": "1000 800 331 441", "FocusFrameSize": "100x 50",
		"FocusDistance2": "1.25 m", "ISOSetting": "Auto", "ImageStabilization": "On", "CreativeStyle": "Standard",
	}
	grouped := map[string]any{
		"ExifIFD:WhiteBalance": "Manual", "Sony:Copy1:FocusMode": "MF", "IFD1:Model": "other",
		"XMP:FocusFrameSize": "120x90", "Sony:AFPointsUsed": "(none)",
	}
	for k, v := range flat {
		switch k {
		case "Make", "Model":
			grouped["IFD0:Copy1:"+k] = v
		case "FocusDistance2":
			grouped["Composite:"+k] = v
		default:
			grouped["Sony:"+k] = v
		}
	}
	r := parsed(t, flat)
	if !reflect.DeepEqual(r, parsed(t, grouped)) {
		t.Fatal("different results for flat and grouped Sony tags")
	}
	equal(t, r.WBMode, "auto")
	equal(t, r.WBSource, "Sony:WhiteBalance")
	equal(t, r.WBShiftLayout, "sony_ab_gm")
	equal(t, r.WBShift1, 0.0)
	equal(t, r.WBShift2, 0.0)
	equal(t, r.AutoISO, true)
	equal(t, r.StabilizationMode, "on")
	equal(t, r.PictureProfile, "standard")
	equal(t, r.FocusMode, "af_c")
	equal(t, r.AFAreaMode, "animal_eye_tracking")
	equal(t, r.FocusDistanceM, 1.25)
	if r.TemperatureK != nil || r.FocusAcquired != nil || r.FocusResultSource != nil || len(r.Regions) != 1 {
		t.Fatal("inferred a temperature, a focus result or multiple regions")
	}
	box := r.Regions[0]
	if box.Kind != "af_box" || box.Source != "Sony:FocusLocation+FocusFrameSize" {
		t.Fatal("wrong region or source")
	}
	equal(t, box.ReferenceWidth, int32(1000))
	equal(t, box.ReferenceHeight, int32(800))
	equal(t, box.CenterX, int32(330))
	equal(t, box.CenterY, int32(440))
	equal(t, box.Width, int32(100))
	equal(t, box.Height, int32(50))
}

func TestSonyFallbacks(t *testing.T) {
	r := parsed(t, map[string]any{
		"Make": "Sony", "Model": "ilce-7m4", "FocusMode": "AF-S",
		"FocusLocation2": []int{640, 480, 150, 300}, "FocusFrameSize": "64x32",
		"AFAreaModeSetting": "Zone", "ISOSetting": 800, "FocusDistance2": "0 m",
		"WhiteBalance": "Color Temperature/Color Filter", "ColorTemperature": "4900 K",
		"WBShiftAB_GM_Precise": "13 0", "WBShiftAB_GM": "-2 1",
	})
	if len(r.Regions) != 1 || r.Regions[0].Source != "Sony:FocusLocation2+FocusFrameSize" || r.FocusDistanceM != nil {
		t.Fatal("incorrect alternate frame or invalid distance")
	}
	equal(t, r.AutoISO, false)
	equal(t, r.AFAreaMode, "zone")
	equal(t, r.TemperatureK, int16(4900))
	equal(t, r.WBShift1, -2.0)
	equal(t, r.WBShift2, 1.0)
	r = parsed(t, map[string]any{"Make": "Sony", "WBShiftAB_GM_Precise": "1", "WBShiftAB_GM": "1 0"})
	equal(t, r.WBSource, "Sony:WBShiftAB_GM")
	if Version(" sony ", "ilce-7m5") != 2 || Version("SONY", "ILCE-7M4") != 2 ||
		Version("other", "ILCE-7M5") != CurrentVersion || Version("Sony", "other") != CurrentVersion || MaxVersion() < 2 {
		t.Fatal("incorrect extractor version scope")
	}
}

func TestSonyInvalidOrUnverifiedFrame(t *testing.T) {
	good := map[string]any{
		"Make": "SONY", "Model": "ILCE-7M5", "WhiteBalance": "Auto", "WhiteBalanceFineTune": 0,
		"ISO": 250, "ISOSetting": "Unknown", "FocusMode": "AF-S", "FocusLocation": "640 480 350 200", "FocusFrameSize": "32x64",
	}
	for _, change := range []map[string]any{
		{"FocusMode": "MF"}, {"Model": "unknown"}, {"FocusLocation": "640 480 640 0"},
		{"FocusLocation": "640 480 15"}, {"FocusLocation": "640 480 -1 2"}, {"FocusLocation": "0 0 0 0"},
		{"FocusFrameSize": "n/a"}, {"FocusFrameSize": "32x0"}, {"FocusFrameSize": "100x1000"},
		{"FocusFrameSize": "32x64x2"}, {"FocusFrameSize": "32 64 0"}, {"FocusFrameSize": ""},
	} {
		tags := maps.Clone(good)
		maps.Copy(tags, change)
		r := parsed(t, tags)
		if len(r.Regions) != 0 || r.WBShiftLayout != nil || r.AutoISO != nil {
			t.Fatalf("unexpected fields for %v", change)
		}
		equal(t, r.WBMode, "auto")
	}
	r := parsed(t, map[string]any{
		"IFD0:Make": "Apple", "IFD0:Model": "ILCE-7M5", "Sony:FocusLocation": "100 80 55 20",
		"Sony:FocusFrameSize": "12x30", "Sony:WhiteBalance": "Auto", "Sony:WBShiftAB_GM": "1 -2",
		"Composite:FocusDistance2": "1.56 m",
	})
	if !reflect.DeepEqual(r, Result{}) {
		t.Fatal("applied Sony fields to a different make")
	}
}
