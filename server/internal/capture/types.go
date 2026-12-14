// Package capture 从原片标签快照提取拍摄参数，不访问文件、队列或数据库。
package capture

import "github.com/mental1104/immich/server/internal/whitebalance"

// CurrentVersion 是通用字段的提取版本，单独增加某机型的规则时可独立提高该机型版本。
const CurrentVersion = 1

// Result 仅承载已经核验的字段。nil 表示没有可信数据，0、false 均为有效值。
// 原片身份及版本由任务持有，结果与 Regions 在同一事务替换。
type Result struct {
	WBMode             *string  `json:"wbMode,omitempty"`
	WBVariant          *string  `json:"wbVariant,omitempty"`
	TemperatureK       *int16   `json:"temperatureK,omitempty"`
	WBShiftLayout      *string  `json:"wbShiftLayout,omitempty"`
	WBShift1           *float64 `json:"wbShift1,omitempty"`
	WBShift2           *float64 `json:"wbShift2,omitempty"`
	WBFineTuneRaw      *string  `json:"wbFineTuneRaw,omitempty"`
	WBSource           *string  `json:"wbSource,omitempty"`
	CompensationEV     *float64 `json:"compensationEv,omitempty"`
	CompensationSource *string  `json:"compensationSource,omitempty"`
	MeteringMode       *string  `json:"meteringMode,omitempty"`
	AutoISO            *bool    `json:"autoIso,omitempty"`
	StabilizationMode  *string  `json:"stabilizationMode,omitempty"`
	PictureProfile     *string  `json:"pictureProfile,omitempty"`
	FocusMode          *string  `json:"focusMode,omitempty"`
	AFAreaMode         *string  `json:"afAreaMode,omitempty"`
	FocusAcquired      *bool    `json:"focusAcquired,omitempty"`
	FocusResultSource  *string  `json:"focusResultSource,omitempty"`
	AFStable           *bool    `json:"afStable,omitempty"`
	AFStableSource     *string  `json:"afStableSource,omitempty"`
	AFConfidence       *int32   `json:"afConfidence,omitempty"`
	FocusDistanceM     *float64 `json:"focusDistanceM,omitempty"`
	FocusNearM         *float64 `json:"focusNearM,omitempty"`
	FocusFarM          *float64 `json:"focusFarM,omitempty"`
	Regions            []Region `json:"regions,omitempty"`
}

// Region 的坐标在未旋转的参考画面内。点编号没有可验证位置时仅保留编号。
// 每种 Kind 的 Ordinal 独立从 1 开始。
type Region struct {
	Kind            string  `json:"kind"`
	Ordinal         int32   `json:"ordinal"`
	Source          string  `json:"source"`
	PointCode       *string `json:"pointCode,omitempty"`
	ReferenceWidth  *int32  `json:"referenceWidth,omitempty"`
	ReferenceHeight *int32  `json:"referenceHeight,omitempty"`
	CenterX         *int32  `json:"centerX,omitempty"`
	CenterY         *int32  `json:"centerY,omitempty"`
	Width           *int32  `json:"width,omitempty"`
	Height          *int32  `json:"height,omitempty"`
	Diameter        *int32  `json:"diameter,omitempty"`
}

// WhiteBalance 保留现有 exifInfo.whiteBalance 协议的英文模式及微调显示值。
func (r Result) WhiteBalance() *whitebalance.Info {
	var wb whitebalance.Info
	if r.WBVariant != nil {
		wb.Mode = *r.WBVariant
	}
	if r.TemperatureK != nil {
		wb.Temperature = int(*r.TemperatureK)
	}
	if r.WBFineTuneRaw != nil {
		wb.FineTune = *r.WBFineTuneRaw
	}
	if wb == (whitebalance.Info{}) {
		return nil
	}
	return &wb
}
