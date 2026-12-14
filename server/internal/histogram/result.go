// Package histogram 描述经过色彩处理的图像像素统计，不代表 RAW 传感器的饱和程度。
package histogram

import (
	"encoding/json"
	"errors"
	"math"
)

const (
	CurrentVersion = 1
	Original       = "original"
	Embedded       = "embedded"
	Preview        = "preview"
)

// Result 记录原片、机内嵌入图或历史预览的实际统计尺寸。全透明像素不计入 PixelCount。
type Result struct {
	PixelSource      string     `json:"pixelSource"`
	ColorSpace       string     `json:"colorSpace"`
	AlgorithmVersion int32      `json:"algorithmVersion"`
	Width            int32      `json:"width"`
	Height           int32      `json:"height"`
	PixelCount       int64      `json:"pixelCount"`
	LumaBins         [256]int32 `json:"lumaBins"`
	RedBins          [256]int32 `json:"redBins"`
	GreenBins        [256]int32 `json:"greenBins"`
	BlueBins         [256]int32 `json:"blueBins"`
}

// Decode 验证独立工具的固定协议。不能直接解码到数组，encoding/json 会自动截断或补零。
func Decode(raw json.RawMessage, source, colorSpace string) (*Result, error) {
	var data struct {
		Width, Height                          int32
		PixelCount                             int64
		LumaBins, RedBins, GreenBins, BlueBins []int32
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	if (source != Original && source != Embedded && source != Preview) ||
		(colorSpace != "srgb" && colorSpace != "p3") || data.Width <= 0 || data.Height <= 0 ||
		data.PixelCount <= 0 || data.PixelCount > math.MaxInt32 || data.PixelCount > int64(data.Width)*int64(data.Height) {
		return nil, errors.New("invalid histogram source or dimensions")
	}
	for _, bins := range [][]int32{data.LumaBins, data.RedBins, data.GreenBins, data.BlueBins} {
		if len(bins) != 256 {
			return nil, errors.New("invalid histogram length")
		}
		var total int64
		for _, n := range bins {
			if n < 0 {
				return nil, errors.New("invalid histogram bin")
			}
			total += int64(n)
		}
		if total != data.PixelCount {
			return nil, errors.New("invalid histogram total")
		}
	}
	return &Result{
		PixelSource: source, ColorSpace: colorSpace, AlgorithmVersion: CurrentVersion,
		Width: data.Width, Height: data.Height, PixelCount: data.PixelCount,
		LumaBins: [256]int32(data.LumaBins), RedBins: [256]int32(data.RedBins),
		GreenBins: [256]int32(data.GreenBins), BlueBins: [256]int32(data.BlueBins),
	}, nil
}
