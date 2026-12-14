package capture

import (
	"encoding/json"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/internal/whitebalance"
)

func parsed(t *testing.T, tags map[string]any) Result {
	t.Helper()
	b, err := Snapshot(tags)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func equal[T comparable](t *testing.T, p *T, want T) {
	t.Helper()
	if p == nil {
		t.Fatalf("missing %v", want)
	}
	if *p != want {
		t.Fatalf("got %v want %v", *p, want)
	}
}

func TestNikonFlatAndGrouped(t *testing.T) {
	flat := map[string]any{
		"Make": "NIKON CORPORATION", "Model": "NIKON Z5_2", "AFInfo2Version": "0402",
		"FocusMode": "AF-C", "AFAreaMode": "Wide (L)", "AFCoordinatesAvailable": "Yes",
		"AFImageWidth": 1000.0, "AFImageHeight": 800.0, "AFAreaXPosition": 430.0, "AFAreaYPosition": 311.0,
		"AFAreaWidth": 48.0, "AFAreaHeight": 50.0, "FocusResult": "Out of Focus", "FocusDistance": "2.34 m",
		"ShootingMode": "Single-Frame, Auto ISO", "VibrationReduction": "On", "PictureControlName": "Neutral",
		"WhiteBalance": "Auto1", "ColorTemperatureAuto": json.Number("5200"), "WhiteBalanceFineTune": "0 -2",
		"ExposureCompensation": "-2/3", "MeteringMode": "Multi-segment",
	}
	grouped := map[string]any{"Nikon:Copy1:FocusResult": "Focus", "ExifIFD:WhiteBalance": "Auto", "IFD1:MeteringMode": "Spot"}
	for k, v := range flat {
		switch k {
		case "Make", "Model":
			grouped["IFD0:"+k] = v
		case "ExposureCompensation", "MeteringMode":
			grouped["ExifIFD:"+k] = v
		default:
			grouped["Nikon:"+k] = v
		}
	}
	r := parsed(t, flat)
	if !reflect.DeepEqual(r, parsed(t, grouped)) {
		t.Fatal("flat and grouped results differ")
	}
	equal(t, r.CompensationEV, -2.0/3)
	equal(t, r.CompensationSource, "ExifIFD:ExposureCompensation")
	equal(t, r.MeteringMode, "multi_segment")
	equal(t, r.AutoISO, true)
	equal(t, r.StabilizationMode, "on")
	equal(t, r.PictureProfile, "neutral")
	equal(t, r.FocusMode, "af_c")
	equal(t, r.AFAreaMode, "wide_l")
	equal(t, r.FocusAcquired, false)
	equal(t, r.FocusResultSource, "Nikon:FocusResult")
	equal(t, r.FocusDistanceM, 2.34)
	equal(t, r.WBSource, "Nikon:WhiteBalance")
	equal(t, r.WBMode, "auto")
	equal(t, r.WBVariant, "Auto1")
	equal(t, r.TemperatureK, int16(5200))
	equal(t, r.WBShiftLayout, "nikon_pair")
	equal(t, r.WBShift1, 0.0)
	equal(t, r.WBShift2, -2.0)
	equal(t, r.WBFineTuneRaw, "0 / -2")
	want := Region{Kind: "af_box", Ordinal: 1, Source: "Nikon:AFInfo2/0402",
		ReferenceWidth: new(int32(1000)), ReferenceHeight: new(int32(800)), CenterX: new(int32(430)), CenterY: new(int32(311)), Width: new(int32(48)), Height: new(int32(50))}
	if !reflect.DeepEqual(r.Regions, []Region{want}) {
		t.Fatalf("bad AF box: %+v", r.Regions)
	}
	flat["AutoISO"] = "Off"
	flat["AFAreaXPosition"] = 1000
	r = parsed(t, flat)
	equal(t, r.AutoISO, false)
	equal(t, r.CompensationEV, -2.0/3)
	if len(r.Regions) != 0 {
		t.Fatal("invalid AF box retained")
	}
}

func TestNikonAFPointsAndFallback(t *testing.T) {
	tags := map[string]any{
		"IFD0:Make": "nikon", "IFD0:Model": "NIKON Z5_2", "Nikon:AFInfo2Version": "0402",
		"Nikon:AFCoordinatesAvailable": "No", "Nikon:AFPointsUsed": "B2, C3, M23",
		"Nikon:FocusResult": "Focus", "Nikon:ShootingMode": "Single-Frame",
		"ExifIFD:SubjectArea": "20 30", "ExifIFD:ExifImageWidth": 100, "ExifIFD:ExifImageHeight": 50,
		"ExifIFD:MeteringMode": "Spot",
	}
	r := parsed(t, tags)
	equal(t, r.FocusAcquired, true)
	if r.AutoISO != nil || len(r.Regions) != 4 || r.Regions[3].Kind != "subject" || r.Regions[3].Ordinal != 1 {
		t.Fatalf("unexpected overlap: %+v", r)
	}
	for i, code := range []string{"B2", "C3", "M23"} {
		want := Region{Kind: "af_point", Ordinal: int32(i + 1), Source: "Nikon:AFInfo2/0402", PointCode: &code}
		if !reflect.DeepEqual(r.Regions[i], want) {
			t.Fatalf("bad point %+v", r.Regions[i])
		}
	}
	for _, bad := range []string{"(none)", "A1,A1", "B00", "A24", "N1", "B2,note", strings.Repeat("B1,", 900)} {
		m := maps.Clone(tags)
		m["Nikon:AFPointsUsed"] = bad
		r = parsed(t, m)
		if len(r.Regions) != 1 || r.Regions[0].Kind != "subject" {
			t.Fatal("invalid code affected unrelated region")
		}
		equal(t, r.FocusAcquired, true)
	}
	for k, v := range map[string]any{"IFD0:Make": "Apple", "IFD0:Model": "unknown", "Nikon:AFInfo2Version": "0401"} {
		m := maps.Clone(tags)
		m[k] = v
		r = parsed(t, m)
		equal(t, r.MeteringMode, "spot")
		if r.FocusAcquired != nil || r.FocusResultSource != nil || len(r.Regions) != 1 {
			t.Fatal("unverified layout used Nikon AF rules")
		}
	}
}

func TestAppleFocus(t *testing.T) {
	g := map[string]any{
		"IFD0:Make": "Apple", "Apple:AFStable": "No", "Apple:AFConfidence": 0.0,
		"Apple:FocusDistanceRange": "0.12 - 0.35 m", "Apple:FocusPosition": 121, "Apple:AFMeasuredDepth": 45, "Apple:OISMode": 2,
		"ExifIFD:SubjectArea": []any{0.0, 0.0, 20.0, 30.0}, "ExifIFD:ExifImageWidth": 400, "ExifIFD:ExifImageHeight": 300,
		"ExifIFD:ExposureCompensation": 0, "Apple:ColorTemperature": 4800,
	}
	r := parsed(t, g)
	equal(t, r.AFStable, false)
	equal(t, r.AFStableSource, "Apple:AFStable")
	equal(t, r.AFConfidence, int32(0))
	equal(t, r.FocusNearM, 0.12)
	equal(t, r.FocusFarM, 0.35)
	equal(t, r.CompensationEV, 0.0)
	equal(t, r.TemperatureK, int16(4800))
	if r.FocusAcquired != nil || r.FocusDistanceM != nil || r.StabilizationMode != nil || len(r.Regions) != 1 || r.Regions[0].Kind != "subject" {
		t.Fatal("incorrect inference from Apple tags")
	}
	equal(t, r.Regions[0].CenterX, int32(0))
	equal(t, r.Regions[0].Height, int32(30))
	b, err := json.Marshal(r)
	if err != nil || !strings.Contains(string(b), `"afStable":false`) || !strings.Contains(string(b), `"compensationEv":0`) {
		t.Fatal("lost zero or false")
	}
	r = parsed(t, map[string]any{"Make": "Apple", "AFStable": true, "AFConfidence": 100, "FocusDistanceRange": []float64{0, 1.2}})
	equal(t, r.AFStable, true)
	equal(t, r.AFConfidence, int32(100))
	equal(t, r.FocusNearM, 0.0)
	equal(t, r.FocusFarM, 1.2)
}

func TestStandardSubjectArea(t *testing.T) {
	m := map[string]any{"Make": "other", "ExifImageWidth": 200, "ExifImageHeight": 100, "ExposureCompensation": "+1/3", "SubjectArea": []int{30, 40, 12}}
	r := parsed(t, m)
	if len(r.Regions) != 1 || r.Regions[0].Width != nil || r.Regions[0].Height != nil {
		t.Fatal("missing circle")
	}
	equal(t, r.Regions[0].Diameter, int32(12))
	for _, bad := range []any{"-1 0", "200 80", "1 2 0", "1 2 101", "1 2 0 4", "3 4 10 101", "3 4 5 6 7", []int{1}, []any{1, 2, "note"}} {
		m["SubjectArea"] = bad
		r = parsed(t, m)
		if len(r.Regions) != 0 {
			t.Fatalf("accepted invalid subject %v", bad)
		}
		equal(t, r.CompensationEV, 1.0/3)
	}
}

func TestInvalidValues(t *testing.T) {
	for _, bad := range []any{"/", "1/0", "200", "0/0", "1/2/3", "NaN", "inf", "-100.1", "private note"} {
		r := parsed(t, map[string]any{"Make": "Apple", "ExposureCompensation": bad, "AFConfidence": -1, "FocusDistanceRange": "9.50 - 0.5 m", "AFStable": "unknown"})
		if !reflect.DeepEqual(r, Result{}) {
			t.Fatalf("unexpected fields: %+v", r)
		}
	}
}

func TestWhiteBalanceCompatibility(t *testing.T) {
	for _, m := range []map[string]any{
		{"WhiteBalance": "Auto1", "ColorTemperatureAuto": 5620, "WhiteBalanceFineTune": "2 -1"},
		{"WhiteBalance": "5000K", "ColorTemperatureAuto": 5620, "WhiteBalanceFineTune": "1.5"},
		{"Nikon:Copy1:WhiteBalance": "Natural Auto", "Nikon:Copy10:ColorTemperatureAuto": 5000, "Nikon:Copy2:ColorTemperatureAuto": 4800},
		{"Make": "Canon", "WhiteBalance": "Manual Temperature (Kelvin)", "ColorTemperature": 5321, "WBShiftAB": 1, "WBShiftGM": -2},
		{"Canon:WhiteBalance": "Auto", "Canon:ColorTemperature": 4900, "Canon:ColorTempAsShot": 4600},
		{"WhiteBalance": "Manual Temperature (Kelvin)", "ColorTemperature": 65535, "ColorTempAsShot": 4200},
		{"IFD0:WhiteBalance": "Manual", "XMP-drone-dji:WhiteBalanceCCT": 6500},
		{"WhiteBalanceCCT": "5200 K", "WhiteBalance": "Auto"},
		{"WhiteBalance": "Unknown (77)", "ColorTemperature": "4000kK", "WhiteBalanceFineTune": "999"},
		{"XMP-crs:WhiteBalance": "Manual", "IFD1:WhiteBalance": "Auto"},
	} {
		got, want := parsed(t, m).WhiteBalance(), whitebalance.Parse(m)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("wb %+v, want %+v", got, want)
		}
	}
	r := parsed(t, map[string]any{"Make": "Canon", "WBShiftGM": 1, "ImageStabilization": "Off", "PictureStyle": "Standard", "FocusMode": "One-shot AF"})
	equal(t, r.WBShiftLayout, "canon_ab_gm")
	equal(t, r.WBShift2, 1.0)
	if r.WBShift1 != nil {
		t.Fatal("missing first axis inferred")
	}
	equal(t, r.StabilizationMode, "off")
	equal(t, r.PictureProfile, "standard")
	equal(t, r.FocusMode, "one_shot")
}

func TestProfileOverride(t *testing.T) {
	exact := func(v int) extractFunc[int] { return func(values) *int { return &v } }
	model := profile{makeName: z5II.makeName, model: z5II.model}
	rules := field[int]{z5II: exact(4), model: exact(3), nikon: exact(2), {}: exact(1)}
	equal(t, rules.read(z5II, nil), 4)
	rules[z5II] = extractFunc[int](func(values) *int { return nil })
	equal(t, rules.read(z5II, nil), 3)
	equal(t, rules.read(nikon, nil), 2)
	equal(t, rules.read(apple, nil), 1)
	if Version(" nikon corporation ", "nikon z5_2") != models[model] || Version("unknown", "") != CurrentVersion {
		t.Fatal("version mismatch")
	}
}
