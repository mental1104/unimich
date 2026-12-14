package capture

import (
	"bytes"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func canonExample() map[string]any {
	return map[string]any{
		"Make": "Canon", "Model": "Canon EOS 200D II", "FocusMode": "One-shot AF",
		"AFAreaMode": "Face + Tracking", "ImageStabilization": "On (2)", "MeteringMode": "Evaluative",
		"AFImageWidth": 800, "AFImageHeight": 600, "Orientation": 8,
		"NumAFPoints": 5, "ValidAFPoints": 3, "AFPointsInFocus": "0, 2", "AFPointsSelected": "0,1,2,3,4",
		"AFAreaXPositions": "-100 40 160 0 0", "AFAreaYPositions": "90 30 -40 0 0",
		"AFAreaWidths": []int{80, 20, 44, 0, 0}, "AFAreaHeights": []any{32, 16, 60, 0, 0},
		"FocusDistanceLower": "2.5 m", "FocusDistanceUpper": "4.75 m",
		"WBShiftAB": 1, "WBShiftGM": 0, "WhiteBalance": "Daylight", "ColorTempAsShot": 4600,
	}
}

func TestCanonFlatAndGrouped(t *testing.T) {
	flat := canonExample()
	grouped := map[string]any{
		"ExifIFD:WhiteBalance": "Manual", "XMP:AFPointsInFocus": 1, "Canon:Copy1:AFPointsInFocus": 1,
		"ExifIFD:Copy1:MeteringMode": "Multi-segment",
	}
	for key, value := range flat {
		switch key {
		case "Make", "Model", "Orientation":
			grouped["IFD0:"+key] = value
		default:
			grouped["Canon:"+key] = value
		}
	}
	r := parsed(t, flat)
	if !reflect.DeepEqual(r, parsed(t, grouped)) {
		t.Fatal("incremental and backfill fields differ")
	}
	equal(t, r.FocusMode, "one_shot")
	equal(t, r.AFAreaMode, "face_tracking")
	equal(t, r.StabilizationMode, "on")
	equal(t, r.MeteringMode, "multi_segment")
	equal(t, r.FocusAcquired, true)
	equal(t, r.FocusResultSource, "Canon:AFPointsInFocus")
	equal(t, r.FocusNearM, 2.5)
	equal(t, r.FocusFarM, 4.75)
	equal(t, r.TemperatureK, int16(4600))
	equal(t, r.WBShiftLayout, "canon_ab_gm")
	if len(r.Regions) != 2 || r.FocusDistanceM != nil {
		t.Fatal("expected two in-focus boxes and no invented midpoint")
	}
	for i, want := range [][4]int32{{300, 210, 80, 32}, {560, 340, 44, 60}} {
		box := r.Regions[i]
		if box.Kind != "af_box" || box.Source != canonInFocus || box.Ordinal != int32(i+1) || box.PointCode != nil {
			t.Fatal("wrong box identity")
		}
		equal(t, box.ReferenceWidth, int32(800))
		equal(t, box.ReferenceHeight, int32(600))
		equal(t, box.CenterX, want[0])
		equal(t, box.CenterY, want[1])
		equal(t, box.Width, want[2])
		equal(t, box.Height, want[3])
	}
}

func TestCanonLiveView(t *testing.T) {
	input := canonExample()
	input["Model"] = "Canon EOS M6 Mark II"
	input["FocusMode"] = "AI Focus AF (Live View)"
	input["AFAreaMode"] = "Auto"
	input["NumAFPoints"], input["ValidAFPoints"] = 143, 1
	input["AFPointsInFocus"] = float64(0)
	input["FocusDistanceUpper"] = "inf"
	zeros := strings.Repeat(" 0", 142)
	input["AFAreaWidths"], input["AFAreaHeights"] = "24"+zeros, "32"+zeros
	input["AFAreaXPositions"], input["AFAreaYPositions"] = "0"+zeros, "-30"+zeros
	r := parsed(t, input)
	equal(t, r.FocusMode, "ai_focus")
	equal(t, r.AFAreaMode, "auto")
	equal(t, r.FocusNearM, 2.5)
	if len(r.Regions) != 1 || r.FocusFarM != nil {
		t.Fatal("lost zero index or invented upper bound")
	}
	equal(t, r.Regions[0].CenterY, int32(330))
	input["FocusMode"] = "One-shot AF (Live View)"
	input["FocusDistanceUpper"] = "0.5 m"
	input["ValidAFPoints"] = 143
	values := make([]string, 143)
	for i := range values {
		values[i] = strconv.Itoa(i)
	}
	input["AFPointsInFocus"] = strings.Join(values, ",")
	input["AFAreaWidths"] = strings.TrimSpace(strings.Repeat("20 ", 143))
	input["AFAreaHeights"] = input["AFAreaWidths"]
	input["AFAreaXPositions"] = strings.Join(values, " ")
	r = parsed(t, input)
	equal(t, r.FocusMode, "one_shot")
	if len(r.Regions) != 143 || r.FocusNearM != nil || r.FocusFarM != nil {
		t.Fatal("long point list was truncated or inverted range retained")
	}
	equal(t, r.Regions[142].CenterX, int32(542))
}

func TestCanonMissingAndInvalidAF(t *testing.T) {
	for _, change := range []map[string]any{
		{"AFPointsInFocus": nil}, {"AFPointsInFocus": "(none)"}, {"AFPointsInFocus": "0,,2"},
		{"AFPointsInFocus": "1,1"}, {"AFPointsInFocus": -1}, {"AFPointsInFocus": "0,3"},
		{"NumAFPoints": 144}, {"ValidAFPoints": 0}, {"ValidAFPoints": 6}, {"FocusMode": "MF"},
		{"Model": "Canon EOS 7D Mark II"}, {"Make": "another camera"},
	} {
		input := canonExample()
		maps.Copy(input, change)
		r := parsed(t, input)
		if len(r.Regions) > 0 || r.FocusAcquired != nil || r.FocusResultSource != nil {
			t.Fatalf("inferred focus from %v", change)
		}
	}
	for _, change := range []map[string]any{
		{"AFAreaHeights": []int{20}}, {"AFAreaWidths": "10 private 1 2 3"},
		{"AFAreaXPositions": strings.Repeat(" 0", 144)}, {"AFImageHeight": 0},
		{"AFAreaYPositions": "999 0 -999 0 0"}, {"AFAreaWidths": "0 40 0 0 0"},
	} {
		input := canonExample()
		maps.Copy(input, change)
		b, err := Snapshot(input)
		if err != nil || bytes.Contains(b, []byte("private")) {
			t.Fatal("unsafe snapshot")
		}
		r := parsed(t, input)
		if len(r.Regions) != 0 {
			t.Fatalf("accepted malformed area %v", change)
		}
		equal(t, r.TemperatureK, int16(4600))
	}
	input := canonExample()
	input["AFAreaWidths"] = "0 20 32 0 0"
	r := parsed(t, input)
	if len(r.Regions) != 1 || r.Regions[0].Ordinal != 1 {
		t.Fatal("invalid box should not discard another valid point")
	}
	equal(t, r.Regions[0].CenterX, int32(560))
	r = parsed(t, map[string]any{"Make": "Canon", "WhiteBalance": "Manual"})
	equal(t, r.WBSource, "ExifIFD:WhiteBalance")
	if Version("canon", "canon eos 200d ii") != 2 || Version("Canon", "Canon EOS M6 Mark II") != 2 ||
		Version("Canon", "Canon EOS 7D Mark II") != CurrentVersion || Version("other", eosM6II.model) != CurrentVersion {
		t.Fatal("Canon extractor version not scoped to verified models")
	}
}
