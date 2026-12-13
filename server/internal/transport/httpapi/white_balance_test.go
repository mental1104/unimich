package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/whitebalance"
)

func TestWhiteBalanceVisibility(t *testing.T) {
	row := domain.AssetDetail{Type: "IMAGE", EXIF: &domain.AssetEXIF{}}
	check := func(actor domain.Actor, want string) {
		t.Helper()
		b, err := json.Marshal(assetViewDTO(row, actor))
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && strings.Contains(string(b), "whiteBalance") || want != "" && !strings.Contains(string(b), want) {
			t.Fatalf("unexpected EXIF: %s", b)
		}
	}
	check(domain.Actor{}, "")
	row.EXIF.WhiteBalance = &whitebalance.Info{Mode: "Auto1", Temperature: 5100, FineTune: "0 / 0"}
	check(domain.Actor{}, `"whiteBalance":{"mode":"Auto1","temperature":5100,"fineTune":"0 / 0"}`)
	check(domain.Actor{SharedLink: &domain.SharedLink{}}, "")
	row.EXIF.WhiteBalance = &whitebalance.Info{Mode: "Manual"}
	check(domain.Actor{SharedLink: &domain.SharedLink{ShowMetadata: true}}, `"whiteBalance":{"mode":"Manual"}`)
}
