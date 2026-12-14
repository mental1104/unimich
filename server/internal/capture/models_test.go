package capture

import (
	"maps"
	"reflect"
	"strings"
	"testing"
)

func TestNikon0301(t *testing.T) {
	for _, model := range []string{"NIKON Z 5", "NIKON Z 6_2"} {
		if Version("Nikon Corporation", model) != 3 || MaxVersion() < 3 ||
			Version("OTHER", model) != CurrentVersion || Version("Nikon", "NIKON Z5_2") != CurrentVersion {
			t.Fatal("incorrect Nikon version scope")
		}
		flat := map[string]any{
			"Make": "Nikon", "Model": model, "AFInfo2Version": "0301", "AFCoordinatesAvailable": "Yes",
			"FocusPointSchema": "Off", "AFAreaMode": "Auto (People)", "FocusMode": "AF-S",
			"AFImageWidth": 1200, "AFImageHeight": 800, "AFAreaWidth": 100, "AFAreaHeight": 80,
			"AFAreaXPosition": 820, "AFAreaYPosition": 300, "AFPointsUsed": "E5", "FocusResult": "Focus",
		}
		grouped := map[string]any{"NikonSettings:Copy1:AFAreaMode": "Auto", "IFD1:Model": "other"}
		for k, v := range flat {
			if k == "Make" || k == "Model" {
				grouped["IFD0:"+k] = v
			} else {
				grouped["Nikon:"+k] = v
			}
		}
		r := parsed(t, flat)
		if !reflect.DeepEqual(r, parsed(t, grouped)) || len(r.Regions) != 1 || r.FocusAcquired != nil {
			t.Fatal("inconsistent 0301 box or inferred lock")
		}
		equal(t, r.AFAreaMode, "auto_people")
		box := r.Regions[0]
		if box.Kind != "af_box" || box.PointCode != nil || box.Source != "Nikon:AFInfo2/0301" {
			t.Fatal("incorrect box source or point code")
		}
		equal(t, box.CenterX, int32(820))
		equal(t, box.CenterY, int32(300))
		flat["AFAreaMode"] = "Auto (Animal)"
		equal(t, parsed(t, flat).AFAreaMode, "auto_animal")
		flat["AFAreaXPosition"] = 1200
		if len(parsed(t, flat).Regions) != 0 {
			t.Fatal("out-of-bounds box must not fall back to a point")
		}
		flat["AFCoordinatesAvailable"], flat["FocusPointSchema"], flat["AFAreaMode"] = "No", "81-point", "Auto"
		flat["AFPointsUsed"] = "A1, E5, I9"
		r = parsed(t, flat)
		if len(r.Regions) != 3 || r.FocusAcquired != nil || r.FocusResultSource != nil {
			t.Fatal("missing point codes or inferred lock")
		}
		for i, code := range []string{"A1", "E5", "I9"} {
			want := Region{Kind: "af_point", Ordinal: int32(i + 1), PointCode: &code, Source: "Nikon:AFInfo2/0301"}
			if !reflect.DeepEqual(want, r.Regions[i]) {
				t.Fatal("incorrect point representation")
			}
		}
		for _, change := range []map[string]any{
			{"AFPointsUsed": "J1"}, {"AFPointsUsed": "I10"}, {"AFPointsUsed": "A01"}, {"AFPointsUsed": "E5,E5"},
			{"Make": "other"}, {"Model": "NIKON Z5_2"}, {"AFInfo2Version": "0402"}, {"FocusMode": "MF"},
			{"FocusPointSchema": nil}, {"FocusPointSchema": "299-point"}, {"AFCoordinatesAvailable": nil},
		} {
			in := maps.Clone(flat)
			maps.Copy(in, change)
			if len(parsed(t, in).Regions) != 0 {
				t.Fatalf("accepted unverified point layout %v", change)
			}
		}
	}
}

func TestNikon0402ManualAssist(t *testing.T) {
	r := parsed(t, map[string]any{
		"Make": "Nikon", "Model": "NIKON Z5_2", "AFInfo2Version": "0402", "FocusMode": "Manual",
		"FocusResult": "Out of Focus", "AFAreaMode": "Single", "AFCoordinatesAvailable": "Yes",
		"AFImageWidth": 600, "AFImageHeight": 400, "AFAreaXPosition": 300, "AFAreaYPosition": 180,
		"AFAreaWidth": 30, "AFAreaHeight": 32,
	})
	equal(t, r.FocusMode, "mf")
	equal(t, r.FocusAcquired, false)
	if len(r.Regions) != 1 || r.Regions[0].Source != "Nikon:AFInfo2/0402" || r.Regions[0].Kind != "af_box" {
		t.Fatal("missing manual assist area")
	}
}

func TestCanon65PointLayout(t *testing.T) {
	in := canonExample()
	in["Model"], in["FocusMode"], in["AFAreaMode"] = "Canon EOS 7D Mark II", "AI Servo AF", "Single-point AF"
	in["NumAFPoints"], in["ValidAFPoints"], in["AFPointsInFocus"] = 65, 65, 64
	in["AFAreaWidths"], in["AFAreaHeights"] = strings.Repeat("40 ", 65), strings.Repeat("30 ", 65)
	in["AFAreaXPositions"], in["AFAreaYPositions"] = strings.Repeat("0 ", 64)+"-100", strings.Repeat("0 ", 64)+"50"
	r := parsed(t, in)
	equal(t, r.AFAreaMode, "single")
	equal(t, r.FocusAcquired, true)
	equal(t, r.FocusNearM, 2.5)
	equal(t, r.FocusFarM, 4.75)
	if len(r.Regions) != 1 || r.Regions[0].PointCode != nil || r.Regions[0].Kind != "af_box" {
		t.Fatal("expected one measured box")
	}
	equal(t, r.Regions[0].CenterX, int32(300))
	equal(t, r.Regions[0].CenterY, int32(250))
	delete(in, "NumAFPoints")
	r = parsed(t, in)
	if len(r.Regions) != 0 || r.FocusAcquired != nil || r.FocusNearM != nil || r.FocusFarM != nil {
		t.Fatal("used incomplete 7D II metadata")
	}
	equal(t, r.WBMode, "daylight")
}

func TestStandardSubjects(t *testing.T) {
	in := map[string]any{"Make": "other", "SubjectDistance": "1.5 m", "SubjectLocation": []int{70, 0},
		"ExifImageWidth": 120, "ExifImageHeight": 60, "WhiteBalance": "Auto", "ExposureCompensation": 0}
	r := parsed(t, in)
	equal(t, r.FocusDistanceM, 1.5)
	if r.FocusAcquired != nil || r.FocusMode != nil || len(r.Regions) != 1 || r.Regions[0].Kind != "subject" ||
		r.Regions[0].Source != "ExifIFD:SubjectLocation" || r.Regions[0].Width != nil {
		t.Fatal("subject location is only a center")
	}
	in["SubjectArea"] = "20 10 8 4"
	in["ExifIFD:SubjectDistance"] = "2 m"
	r = parsed(t, in)
	equal(t, r.FocusDistanceM, 2.0)
	if len(r.Regions) != 1 || r.Regions[0].Source != "ExifIFD:SubjectArea" {
		t.Fatal("prefer the subject area")
	}
	in["Make"], in["FocusDistance"] = "Nikon", "3 m"
	equal(t, parsed(t, in).FocusDistanceM, 3.0)
	for _, bad := range []any{nil, 0, "0 m", "undef", "inf", "4294967295 m", "-3 m", "1 ft", "NaN"} {
		r = parsed(t, map[string]any{"SubjectDistance": bad, "XMP-exif:SubjectDistance": "2 m", "SubjectDistanceRange": "Close",
			"SubjectLocation": "1 2 3", "ExifImageWidth": 12, "ExifImageHeight": 8})
		if r.FocusDistanceM != nil || len(r.Regions) != 0 {
			t.Fatalf("invalid distance %v or location", bad)
		}
	}
}

func TestStrippedMakerNotes(t *testing.T) {
	for _, maker := range []string{"NIKON CORPORATION", "SONY", "Canon"} {
		for _, mode := range []string{"Auto", "Manual"} {
			r := parsed(t, map[string]any{"Make": maker, "WhiteBalance": mode})
			equal(t, r.WBSource, "ExifIFD:WhiteBalance")
		}
	}
}
