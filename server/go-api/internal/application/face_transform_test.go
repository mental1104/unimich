package application

import (
	_ "embed"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
	"testing"
)

// faceTransformGolden 仅含冻结参考镜像纯函数的合成坐标，不含媒体或业务夹具。
//
//go:embed testdata/face-transforms.json
var faceTransformGolden []byte

// expectedFaceBox 保留 JS JSON.stringify 将非有限数编码为 null 的可空数值结果。
type expectedFaceBox struct {
	Width  *float64 `json:"imageWidth"`
	Height *float64 `json:"imageHeight"`
	X1     *float64 `json:"boundingBoxX1"`
	X2     *float64 `json:"boundingBoxX2"`
	Y1     *float64 `json:"boundingBoxY1"`
	Y2     *float64 `json:"boundingBoxY2"`
}

// transformPointFixture 是 JSON 黄金点，转入私有 facePoint 前保持显式坐标字段。
type transformPointFixture struct{ X, Y float64 }

// assertFaceNumber 检查 t 中 label 的 got 与 want；nil 表示原 JS 非有限结果，finite 时要求整数输出完全相同。
func assertFaceNumber(t *testing.T, label string, got float64, want *float64) {
	t.Helper()
	if want == nil {
		if !math.IsNaN(got) && !math.IsInf(got, 0) {
			t.Errorf("%s expected non-finite result, got %v", label, got)
		}
		return
	}
	if got != *want {
		t.Errorf("%s: got %v, expected %v", label, got, *want)
	}
}

// TestFaceTransformReference 对照真实 TS 工具的正向框和逆向点，覆盖裁剪、旋转、镜像、缩放及 JSON null 边界。
func TestFaceTransformReference(t *testing.T) {
	var golden struct {
		Forward []struct {
			Name     string
			Box      domain.FaceBox
			Frame    domain.FaceFrame
			Expected expectedFaceBox
		}
		Inverse []struct {
			Name          string
			Points        [2]transformPointFixture
			Edits         []domain.FaceEdit
			Width, Height float64
			Expected      struct {
				Points                      [2]transformPointFixture
				CurrentWidth, CurrentHeight float64
			}
		}
	}
	if e := json.Unmarshal(faceTransformGolden, &golden); e != nil {
		t.Fatal(e)
	}
	for _, row := range golden.Forward {
		// 子用例逐字段比较最终像素整数，不能使用宽松浮点容差掩盖边界截断差异。
		t.Run(row.Name, func(t *testing.T) {
			got := displayedFaceBox(row.Box, row.Frame)
			assertFaceNumber(t, "width", got.ImageWidth, row.Expected.Width)
			assertFaceNumber(t, "height", got.ImageHeight, row.Expected.Height)
			assertFaceNumber(t, "x1", got.X1, row.Expected.X1)
			assertFaceNumber(t, "x2", got.X2, row.Expected.X2)
			assertFaceNumber(t, "y1", got.Y1, row.Expected.Y1)
			assertFaceNumber(t, "y2", got.Y2, row.Expected.Y2)
		})
	}
	for _, row := range golden.Inverse {
		// 逆变换的原始浮点点尚未取整，只容忍机器精度；最终 HTTP 编辑框仍需端到端验收。
		t.Run(row.Name, func(t *testing.T) {
			points := [2]facePoint{{row.Points[0].X, row.Points[0].Y}, {row.Points[1].X, row.Points[1].Y}}
			got, width, height := transformFacePoints(points, row.Edits, row.Width, row.Height, true)
			if width != row.Expected.CurrentWidth || height != row.Expected.CurrentHeight {
				t.Fatal("coordinate space dimensions differ")
			}
			for i, p := range got {
				if math.Abs(p.x-row.Expected.Points[i].X) > 1e-10 || math.Abs(p.y-row.Expected.Points[i].Y) > 1e-10 {
					t.Errorf("point %d differs: %v", i, p)
				}
			}
		})
	}
}
