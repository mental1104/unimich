package histogram

import (
	"encoding/json"
	"testing"
)

func TestDecode(t *testing.T) {
	want := Result{Width: 3, Height: 2, PixelCount: 5, PixelSource: Embedded, ColorSpace: "srgb", AlgorithmVersion: CurrentVersion}
	want.RedBins[255], want.GreenBins[0], want.BlueBins[0], want.LumaBins[54] = 5, 5, 5, 5
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(raw, Embedded, "srgb")
	if err != nil || got == nil || *got != want {
		t.Fatalf("valid histogram was not preserved: %v", err)
	}
	for _, test := range []struct {
		name, field string
		value       any
	}{
		{"negative dimension", "width", -1},
		{"empty height", "height", 0},
		{"missing channel", "blueBins", nil},
		{"extra bin", "redBins", append(want.RedBins[:], 0)},
		{"missing bin", "greenBins", want.GreenBins[:255]},
		{"negative bin", "greenBins", [256]int32{6, -1}},
		{"wrong total", "lumaBins", [256]int32{4}},
		{"overflow", "pixelCount", 1 << 31},
		{"too many pixels", "pixelCount", 7},
		{"empty image", "pixelCount", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var bad map[string]any
			if err := json.Unmarshal(raw, &bad); err != nil {
				t.Fatal(err)
			}
			bad[test.field] = test.value
			payload, err := json.Marshal(bad)
			if err != nil {
				t.Fatal(err)
			}
			if h, err := Decode(payload, Original, "p3"); err == nil || h != nil {
				t.Fatal("accepted an invalid histogram")
			}
		})
	}
	if _, err := Decode(raw, "other", "srgb"); err == nil {
		t.Fatal("accepted unknown source")
	}
	if _, err := Decode(raw, Preview, "unknown"); err == nil {
		t.Fatal("accepted unknown colour space")
	}
	if _, err := Decode([]byte("{"), Preview, "srgb"); err == nil {
		t.Fatal("accepted malformed JSON")
	}
}
