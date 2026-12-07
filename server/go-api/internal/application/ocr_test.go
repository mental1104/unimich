package application

import (
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
	"os"
	"testing"
)

// TestOCRTransformReference 用冻结 TS 生成的独立样本验证四角顺序、越界、镜像、EXIF 与非有限数；不代表模型或完整 HTTP 验收。
// t 记录每个独立样本的偏差，黄金 fixture 不由 Go 被测实现生成。
func TestOCRTransformReference(t *testing.T) {
	raw, e := os.ReadFile("testdata/ocr-transforms.json")
	if e != nil {
		t.Fatal(e)
	}
	var reference struct {
		SourceImage string `json:"sourceImage"`
		Cases       []struct {
			Name     string                     `json:"name"`
			Box      domain.OCRBox              `json:"box"`
			Frame    domain.FaceFrame           `json:"frame"`
			Expected map[string]json.RawMessage `json:"expected"`
		} `json:"cases"`
	}
	if e = json.Unmarshal(raw, &reference); e != nil {
		t.Fatal(e)
	}
	if len(reference.Cases) < 20 {
		t.Fatal("missing independent OCR reference cases")
	}
	for _, item := range reference.Cases {
		t.Run(item.Name, func(t *testing.T) {
			actual := displayedOCRBox(item.Box, item.Frame)
			values := map[string]float64{"x1": actual.X1, "y1": actual.Y1, "x2": actual.X2, "y2": actual.Y2, "x3": actual.X3, "y3": actual.Y3, "x4": actual.X4, "y4": actual.Y4}
			for key, value := range values {
				raw := item.Expected[key]
				if string(raw) == "null" {
					if !math.IsNaN(value) && !math.IsInf(value, 0) {
						t.Errorf("%s expected nonfinite source result", key)
					}
					continue
				}
				var expected float64
				if e := json.Unmarshal(raw, &expected); e != nil {
					t.Fatal(e)
				}
				if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value-expected) > 1e-14 {
					t.Errorf("%s got %.17g want %.17g", key, value, expected)
				}
			}
			if actual.ID != item.Box.ID || actual.AssetID != item.Box.AssetID || actual.Text != item.Box.Text || actual.BoxScore != item.Box.BoxScore || actual.TextScore != item.Box.TextScore {
				t.Error("OCR projection changed identity or recognition values")
			}
		})
	}
}
