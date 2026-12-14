package ports

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"math"
	"testing"
)

func TestPhotoReviewContract(t *testing.T) {
	encode := func(frame image.Image) string {
		t.Helper()
		var buf bytes.Buffer
		if err := png.Encode(&buf, frame); err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	full := PhotoReview{
		Role: "overall", Light: "layered", A50: 100, Vertical: 64,
		Bands: []float64{0, 50, 100}, Spots: []ReviewSpot{}, Picks: []int{}, Objects: []ReviewObject{},
		Heat: encode(image.NewGray(image.Rect(0, 0, 64, 64))),
	}
	summary := full.Summary()
	if !ValidatePhotoReview(&full, true) || ValidatePhotoReview(&full, false) ||
		!ValidatePhotoReview(&summary, false) || ValidatePhotoReview(&summary, true) {
		t.Fatal("invalid zero-energy review or heat in summary")
	}
	full.Role = "single"
	full.A50 = 7
	full.Spots = []ReviewSpot{{X: 1, Y: 0, Mass: 100}}
	full.Objects = []ReviewObject{{ClassID: 79, Score: 1, Area: 100, Density: 10000, Outline: []FramingPoint{{}, {X: 1}, {Y: 1}}}}
	full.Picks = []int{0}
	summary = full.Summary()
	if !ValidatePhotoReview(&full, true) || !ValidatePhotoReview(&summary, false) || summary.Objects[0].Outline != nil || len(full.Objects[0].Outline) != 3 {
		t.Fatal("summary mutated detail or retained outline")
	}
	for _, heat := range []string{"invalid", encode(image.NewGray(image.Rect(0, 0, 32, 64))), encode(image.NewRGBA(image.Rect(0, 0, 64, 64)))} {
		bad := full
		bad.Heat = heat
		if ValidatePhotoReview(&bad, true) {
			t.Fatal("accepted invalid heat")
		}
	}
	badDelta := 101.0
	for name, change := range map[string]func(*PhotoReview){
		"role":     func(r *PhotoReview) { r.Role = "invalid" },
		"light":    func(r *PhotoReview) { r.Light = "invalid" },
		"a50":      func(r *PhotoReview) { r.A50 = math.NaN() },
		"vertical": func(r *PhotoReview) { r.Vertical = 65 },
		"bands":    func(r *PhotoReview) { r.Bands = []float64{0, 1, 101} },
		"spots":    func(r *PhotoReview) { r.Spots = make([]ReviewSpot, 6) },
		"null":     func(r *PhotoReview) { r.Picks = nil },
		"index":    func(r *PhotoReview) { r.Picks = []int{1} },
		"class":    func(r *PhotoReview) { r.Objects[0].ClassID = 80 },
		"object":   func(r *PhotoReview) { r.Objects[0].X = -1 },
		"delta":    func(r *PhotoReview) { r.Objects[0].Delta = &badDelta },
		"outline":  func(r *PhotoReview) { r.Objects[0].Outline = full.Objects[0].Outline },
	} {
		bad := full.Summary()
		change(&bad)
		if ValidatePhotoReview(&bad, false) {
			t.Fatalf("accepted bad %s", name)
		}
	}
}
