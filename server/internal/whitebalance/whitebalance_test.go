package whitebalance

import (
	"encoding/json"
	"maps"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		name string
		tags map[string]any
		want Info
	}{
		{"Nikon overrides generic EXIF", map[string]any{
			"ExifIFD:WhiteBalance": "Auto", "Nikon:Copy1:WhiteBalance": "Auto1",
			"Nikon:ColorTemperatureAuto": 4810.0, "Nikon:WhiteBalanceFineTune": "2 -1",
		}, Info{"Auto1", 4810, "+2 / -1"}},
		{"Nikon natural light and fractional fine tune", map[string]any{
			"Nikon:WhiteBalance": "NATURAL AUTO", "Nikon:Copy1:ColorTemperatureAuto": "4350 K",
			"Nikon:Copy2:WhiteBalanceFineTune": "-0.25 +1.5",
		}, Info{"Natural Auto", 4350, "-0.25 / +1.5"}},
		{"Nikon explicit temperature wins", map[string]any{
			"Nikon:WhiteBalance": " 5000K ", "Nikon:ColorTemperatureAuto": 5120, "Nikon:WhiteBalanceFineTune": "0 0",
		}, Info{"Manual", 5000, "0 / 0"}},
		{"Nikon preset does not use automatic estimate", map[string]any{
			"Nikon:WhiteBalance": "Sunny", "Nikon:ColorTemperatureAuto": 5120, "ExifIFD:WhiteBalance": "Auto",
		}, Info{Mode: "Sunny"}},
		{"Nikon manual does not use automatic estimate", map[string]any{
			"Nikon:ColorTemperatureAuto": 4600, "ExifIFD:WhiteBalance": "Manual",
		}, Info{Mode: "Manual"}},
		{"Nikon flat", map[string]any{
			"WhiteBalance": "AUTO0", "ColorTemperatureAuto": json.Number("5143"), "WhiteBalanceFineTune": 1.0,
		}, Info{"Auto0", 5143, "+1"}},
		{"Apple", map[string]any{
			"ExifIFD:Copy1:WhiteBalance": "Auto", "Apple:ColorTemperature": 5388,
		}, Info{Mode: "Auto", Temperature: 5388}},
		{"Apple flat", map[string]any{
			"Make": "Apple", "ColorTemperature": 5324.0,
		}, Info{Temperature: 5324}},
		{"DJI", map[string]any{
			"IFD0:WhiteBalance": "Manual", "XMP-drone-dji:WhiteBalanceCCT": 6500,
		}, Info{Mode: "Manual", Temperature: 6500}},
		{"DJI flat", map[string]any{
			"WhiteBalanceCCT": "5700", "WhiteBalance": "Auto",
		}, Info{Mode: "Auto", Temperature: 5700}},
		{"Canon manual setpoint", map[string]any{
			"Canon:WhiteBalance": "Manual Temperature (Kelvin)", "Canon:ColorTempAsShot": 4820, "Canon:ColorTemperature": 4800,
			"Canon:WBShiftAB": -3.0, "Canon:Copy1:WBShiftGM": -4,
		}, Info{"Manual Temperature (Kelvin)", 4800, "A-B -3 / G-M -4"}},
		{"Canon automatic ignores stored setpoint", map[string]any{
			"Canon:WhiteBalance": "Auto", "Canon:ColorTempAsShot": 4300, "Canon:ColorTemperature": 6000,
			"Canon:WBShiftAB": 0, "Canon:WBShiftGM": 1,
		}, Info{"Auto", 4300, "A-B 0 / G-M +1"}},
		{"Canon flat preset", map[string]any{
			"Make": "Canon", "WhiteBalance": "Daylight", "ColorTemperature": 6300, "WBShiftGM": -2,
		}, Info{Mode: "Daylight", FineTune: "G-M -2"}},
		{"Canon flat falls back to as shot", map[string]any{
			"WhiteBalance": "Manual Temperature (Kelvin)", "ColorTemperature": 65535, "ColorTempAsShot": 4200,
		}, Info{Mode: "Manual Temperature (Kelvin)", Temperature: 4200}},
		{"Sony ILCE-7M5 ARW and JPEG", map[string]any{
			"IFD0:Make": "SONY", "IFD0:Model": "ILCE-7M5", "Sony:WhiteBalance": "Auto", "Sony:ColorTemperature": "Auto",
			"Sony:WBShiftAB_GM_Precise": "0.00 0.00", "Sony:WBShiftAB_GM": "0 0", "Sony:WhiteBalanceFineTune": 0,
		}, Info{Mode: "Auto", FineTune: "A-B 0 / G-M 0"}},
		{"Sony grouped manual prefers precise pair", map[string]any{
			"ExifIFD:WhiteBalance": "Manual", "Sony:Copy1:WhiteBalance": "Color Temperature/Color Filter",
			"Sony:Copy1:ColorTemperature": "5200 K", "Sony:WBShiftAB_GM": "2 0",
			"Sony:Copy2:WBShiftAB_GM_Precise": "2.00 1.00", "Sony:Copy1:WBShiftAB_GM_Precise": "1.50 -0.25",
		}, Info{"Manual Temperature (Kelvin)", 5200, "A-B +1.5 / G-M -0.25"}},
		{"Sony flat manual", map[string]any{
			"Make": "Sony", "WhiteBalance": "Color Temperature", "ColorTemperature": 4900,
			"WBShiftAB_GM_Precise": "-0.50 1.75", "WBShiftAB_GM": "-1 2", "WhiteBalanceFineTune": 0,
		}, Info{"Manual Temperature (Kelvin)", 4900, "A-B -0.5 / G-M +1.75"}},
		{"Sony flat auto ignores stored setpoint and single tune", map[string]any{
			"Make": "SONY", "WhiteBalance": "Auto", "ColorTemperature": 6000, "WhiteBalanceFineTune": 2,
		}, Info{Mode: "Auto"}},
		{"Sony preset ignores temperature and falls back to valid pair", map[string]any{
			"Sony:WhiteBalance": "Underwater", "ExifIFD:WhiteBalance": "Auto", "Sony:ColorTemperature": 6000,
			"Sony:WBShiftAB_GM_Precise": "0 13", "Sony:WBShiftAB_GM": "-2 0",
		}, Info{Mode: "Underwater", FineTune: "A-B -2 / G-M 0"}},
		{"Sony generic manual is not a Kelvin setting", map[string]any{
			"IFD0:Make": "SONY", "ExifIFD:WhiteBalance": "Manual", "Sony:ColorTemperature": 5500,
			"Sony:WhiteBalanceFineTune": 0,
		}, Info{Mode: "Manual"}},
		{"Sony shift only", map[string]any{
			"Sony:WBShiftAB_GM_Precise": "-0.00 +0.25",
		}, Info{FineTune: "A-B 0 / G-M +0.25"}},
		{"unknown vendor mode falls back to EXIF", map[string]any{
			"Nikon:WhiteBalance": "private note", "ExifIFD:WhiteBalance": "Auto", "IFD0:WhiteBalance": "Manual",
		}, Info{Mode: "Auto"}},
		{"main tag then lowest copy", map[string]any{
			"Nikon:WhiteBalance": "Auto2", "Nikon:Copy1:WhiteBalance": "Cloudy", "Nikon:Copy2:WhiteBalance": "Manual",
			"Nikon:Copy10:ColorTemperatureAuto": 4180, "Nikon:Copy2:ColorTemperatureAuto": 4710,
		}, Info{Mode: "Auto2", Temperature: 4710}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := maps.Clone(tc.tags)
			if got := Parse(tc.tags); got == nil || *got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			if !maps.Equal(before, tc.tags) {
				t.Fatal("Parse mutated input")
			}
		})
	}
}

func TestNoEvidence(t *testing.T) {
	for _, tags := range []map[string]any{
		nil,
		{"WhiteBalance": "Unknown (99)", "WhiteBalanceFineTune": "0 1 2", "ColorTemperature": 5200},
		{"XMP-crs:WhiteBalance": "Auto", "XMP-crs:Temperature": 4400, "XMP-crs:Tint": -4, "XMP-exif:WhiteBalance": "Manual"},
		{"IFD1:WhiteBalance": "Auto", "LightSource": "Flash", "AsShotNeutral": "0.5 1 0.6", "WB_RBLevels": "2 1.5"},
		{"Nikon:ColorTemperatureAuto": 4600, "Canon:ColorTemperature": 5700, "Canon:ColorTempDaylight": 5100},
		{"Nikon:WhiteBalance": "5000kK", "Apple:ColorTemperature": -1, "WhiteBalanceCCT": 25001, "ColorTempAsShot": 999},
		{"WhiteBalance": "Manual\nprivate", "WhiteBalanceFineTune": "2 leaked", "WBShiftGM": "NaN", "WBShiftAB": 999},
		{"Apple:ColorTemperature": 4515.5, "WhiteBalance": map[string]any{"mode": "Auto"}, "WBShiftAB": "1e-3"},
		{"Canon:Copy1:Other:WhiteBalance": "Auto", "Apple:Copy0:ColorTemperature": 4400, "ExifIFD:Copy:WhiteBalance": "Auto"},
		{"Make": "SONY", "WhiteBalanceFineTune": 0, "ColorTemperature": 5100, "WBShiftAB_GM_Precise": "0"},
		{"Sony:WhiteBalanceFineTune": 2, "Sony:WBShiftAB_GM_Precise": "0 0 1", "Sony:WBShiftAB_GM": "0 junk"},
		{"Make": "SONY", "XMP-crs:WBShiftAB_GM_Precise": "1 2", "IFD1:WBShiftAB_GM": "3 4"},
	} {
		if got := Parse(tags); got != nil {
			t.Errorf("unexpected result %+v for %v", got, tags)
		}
	}
}

func TestJSONOmitsMissingFields(t *testing.T) {
	b, err := json.Marshal(Parse(map[string]any{"WhiteBalanceFineTune": "0 0"}))
	if err != nil || string(b) != `{"fineTune":"0 / 0"}` {
		t.Fatalf("got %s (%v)", b, err)
	}
}
