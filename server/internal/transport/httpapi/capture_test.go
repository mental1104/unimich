package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/internal/capture"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/histogram"
)

func TestCaptureDetailVisibility(t *testing.T) {
	h := &domain.AssetHistogram{Result: histogram.Result{Width: 1, Height: 1, PixelCount: 1,
		PixelSource: histogram.Embedded, AlgorithmVersion: 1, ColorSpace: "srgb"}, Luma0Ratio: 1}
	h.RedBins[0], h.GreenBins[0], h.BlueBins[0], h.LumaBins[0] = 1, 1, 1, 1
	info := &capture.Result{
		CompensationEV: new(0.0), FocusAcquired: new(false),
		Regions: []capture.Region{{Kind: "af_point", Ordinal: 1, Source: "test", PointCode: new("B4")}},
	}
	row := domain.AssetDetail{Type: "IMAGE", EXIF: &domain.AssetEXIF{Capture: info, Histogram: h}}
	check := func(v any, visible bool) {
		t.Helper()
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if !visible {
			for _, key := range []string{`"capture"`, `"histogram"`, `"pointCode"`, `"lumaBins"`} {
				if strings.Contains(string(data), key) {
					t.Fatalf("unexpected %s in response", key)
				}
			}
			return
		}
		var view struct {
			ExifInfo struct {
				Capture struct {
					CompensationEv *float64
					FocusAcquired  *bool
					Regions        []struct{ PointCode string }
				}
				Histogram struct {
					LumaBins, RedBins, GreenBins, BlueBins []int32
					Luma0Ratio, Luma255Ratio               *float64
				}
			}
		}
		if err := json.Unmarshal(data, &view); err != nil {
			t.Fatal(err)
		}
		c, bins := view.ExifInfo.Capture, view.ExifInfo.Histogram
		if c.CompensationEv == nil || *c.CompensationEv != 0 || c.FocusAcquired == nil || *c.FocusAcquired ||
			len(c.Regions) != 1 || c.Regions[0].PointCode != "B4" || strings.Contains(string(data), `"afStable"`) {
			t.Fatal("missing, false or zero capture values changed")
		}
		if bins.Luma0Ratio == nil || bins.Luma255Ratio == nil || *bins.Luma0Ratio != 1 || *bins.Luma255Ratio != 0 {
			t.Fatal("incorrect histogram endpoints")
		}
		for _, channel := range [][]int32{bins.LumaBins, bins.RedBins, bins.GreenBins, bins.BlueBins} {
			if len(channel) != 256 || channel[0] != 1 {
				t.Fatal("invalid channel in histogram response")
			}
		}
	}
	check(assetViewDTO(row, domain.Actor{}), true)
	check(assetViewDTO(row, domain.Actor{SharedLink: &domain.SharedLink{ShowMetadata: true}}), true)
	check(assetViewDTO(row, domain.Actor{SharedLink: &domain.SharedLink{}}), false)
	check(assetDTO(row, domain.Actor{}), false)
	row.Type = "VIDEO"
	check(assetViewDTO(row, domain.Actor{}), false)
	row.Type, row.EXIF = "IMAGE", &domain.AssetEXIF{}
	check(assetViewDTO(row, domain.Actor{}), false)
}
