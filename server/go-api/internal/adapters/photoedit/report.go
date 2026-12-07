package photoedit

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"unicode/utf16"
)

var errReport = errors.New("invalid stored photo edit report")

// histogramDTO 保留原报告五个必填有限数值；指针区分合法零值与缺失/null。
type histogramDTO struct {
	Dark   *float64 `json:"darkPercent"`
	Middle *float64 `json:"middlePercent"`
	Bright *float64 `json:"brightPercent"`
	Black  *float64 `json:"blackClippedPercent"`
	White  *float64 `json:"whiteClippedPercent"`
}

// stepDTO 是原三套操作流中的必填工具、调整和停止检查点，空字符串仍合法。
type stepDTO struct {
	Tool   *string `json:"tool"`
	Change *string `json:"change"`
	Check  *string `json:"check"`
}

// regionDTO 是原片百分比坐标和局部曝光，不额外施加原Schema未要求的坐标和约束。
type regionDTO struct {
	Kind     *string  `json:"kind"`
	Shape    *string  `json:"shape"`
	Target   *string  `json:"target"`
	X        *float64 `json:"x"`
	Y        *float64 `json:"y"`
	Width    *float64 `json:"width"`
	Height   *float64 `json:"height"`
	Exposure *float64 `json:"exposure"`
}

// cropDTO 保存原片四边裁去比例，每边独立限制0..30。
type cropDTO struct {
	Left   *float64 `json:"left"`
	Top    *float64 `json:"top"`
	Right  *float64 `json:"right"`
	Bottom *float64 `json:"bottom"`
}

// renderDTO 保存原全局调整及可选regions；RawMessage区分首版缺失与非法显式null。
type renderDTO struct {
	Crop       *cropDTO        `json:"crop"`
	Exposure   *float64        `json:"exposure"`
	Warmth     *float64        `json:"warmth"`
	Contrast   *float64        `json:"contrast"`
	Saturation *float64        `json:"saturation"`
	Regions    json.RawMessage `json:"regions,omitempty"`
}

// planDTO 保存原Codex建议和三套操作流，未知字段随JSON边界解码剔除。
type planDTO struct {
	Verdict     *string    `json:"verdict"`
	Score       *float64   `json:"score"`
	Diagnosis   *string    `json:"diagnosis"`
	Style       *string    `json:"style"`
	Mask        *string    `json:"mask"`
	Curve       *string    `json:"curve"`
	Recoverable *string    `json:"recoverable"`
	Limits      *string    `json:"limits"`
	Lightroom   []*stepDTO `json:"lightroom"`
	Snapseed    []*stepDTO `json:"snapseed"`
	Photomator  []*stepDTO `json:"photomator"`
	Render      *renderDTO `json:"render"`
}

// reviewDTO 保存上传版已有评价；数组允许空但不允许null或非字符串元素。
type reviewDTO struct {
	Verdict      *string   `json:"verdict"`
	Improvements []*string `json:"improvements"`
	Regressions  []*string `json:"regressions"`
	Next         *string   `json:"nextStep"`
}

// codexReportDTO 是原kind=codex持久报告，不含上传版字段。
type codexReportDTO struct {
	Kind     string        `json:"kind"`
	Source   *string       `json:"source"`
	Original *histogramDTO `json:"original"`
	Plan     *planDTO      `json:"plan"`
}

// uploadReportDTO 的Parent必填且可空，规范化时只保留原直系父版直方图。
type uploadReportDTO struct {
	Kind     string          `json:"kind"`
	Source   *string         `json:"source"`
	Original *histogramDTO   `json:"original"`
	Parent   json.RawMessage `json:"parent"`
	Edited   *histogramDTO   `json:"edited"`
	Review   *reviewDTO      `json:"review"`
}

// finiteRange 校验value存在、有限且在闭区间min..max，integer只接受整数；不转换字符串或null。
func finiteRange(value *float64, min, max float64, integer bool) bool {
	return value != nil && !math.IsNaN(*value) && !math.IsInf(*value, 0) && *value >= min && *value <= max && (!integer || math.Trunc(*value) == *value)
}

// histogramValid 检查value的五个原始有限数值；原Schema没有额外0..100范围，不补造约束。
func histogramValid(value *histogramDTO) bool {
	return value != nil && finiteRange(value.Dark, -math.MaxFloat64, math.MaxFloat64, false) && finiteRange(value.Middle, -math.MaxFloat64, math.MaxFloat64, false) && finiteRange(value.Bright, -math.MaxFloat64, math.MaxFloat64, false) && finiteRange(value.Black, -math.MaxFloat64, math.MaxFloat64, false) && finiteRange(value.White, -math.MaxFloat64, math.MaxFloat64, false)
}

// textChoice 要求value存在且属于choices，字符串不做trim或大小写折叠。
func textChoice(value *string, choices ...string) bool {
	if value == nil {
		return false
	}
	for _, candidate := range choices {
		if *value == candidate {
			return true
		}
	}
	return false
}

// workflowValid 保留原1..9步限制和每步三个必填字符串，拒绝null步骤。
func workflowValid(value []*stepDTO) bool {
	if len(value) < 1 || len(value) > 9 {
		return false
	}
	for _, step := range value {
		if step == nil || step.Tool == nil || step.Change == nil || step.Check == nil {
			return false
		}
	}
	return true
}

// regionsValid 验证value最多四个固定选区及UTF-16字符长度，不增加跨坐标的几何约束。
func regionsValid(value []*regionDTO) bool {
	if value == nil || len(value) > 4 {
		return false
	}
	for _, r := range value {
		if r == nil || !textChoice(r.Kind, "mask", "light") || !textChoice(r.Shape, "ellipse", "rectangle") || r.Target == nil {
			return false
		}
		length := len(utf16.Encode([]rune(*r.Target)))
		if length < 1 || length > 60 || !finiteRange(r.X, 0, 97, false) || !finiteRange(r.Y, 0, 97, false) || !finiteRange(r.Width, 3, 100, false) || !finiteRange(r.Height, 3, 100, false) || !finiteRange(r.Exposure, -1, 1, false) {
			return false
		}
	}
	return true
}

// reportJSON 将经过固定Schema验证的value编码为JSON；保留HTML字符，避免额外改变原报告内容。
func reportJSON(value any) (json.RawMessage, error) {
	var output bytes.Buffer
	encoder := json.NewEncoder(&output)
	encoder.SetEscapeHTML(false)
	if e := encoder.Encode(value); e != nil {
		return nil, e
	}
	return bytes.TrimSuffix(output.Bytes(), []byte{'\n'}), nil
}

// renderValid 检查原全局边界，并把存在的regions规范化为只含已定义字段；首版缺失保持缺失。
func renderValid(value *renderDTO) bool {
	if value == nil || value.Crop == nil || !finiteRange(value.Crop.Left, 0, 30, false) || !finiteRange(value.Crop.Top, 0, 30, false) || !finiteRange(value.Crop.Right, 0, 30, false) || !finiteRange(value.Crop.Bottom, 0, 30, false) || !finiteRange(value.Exposure, -1, 1, false) || !finiteRange(value.Warmth, -0.15, 0.15, false) || !finiteRange(value.Contrast, -0.3, 0.3, false) || !finiteRange(value.Saturation, 0.6, 1.4, false) {
		return false
	}
	if value.Regions != nil {
		var regions []*regionDTO
		if decodeReportJSON(value.Regions, &regions) != nil || !regionsValid(regions) {
			return false
		}
		raw, e := reportJSON(regions)
		if e != nil {
			return false
		}
		value.Regions = raw
	}
	return true
}

// planValid 检查value的原必填说明、整数评分、操作流和可应用参数；不恢复或生成缺失建议。
func planValid(value *planDTO) bool {
	return value != nil && value.Verdict != nil && value.Diagnosis != nil && value.Style != nil && value.Mask != nil && value.Curve != nil && value.Recoverable != nil && value.Limits != nil && finiteRange(value.Score, 0, 10, true) && workflowValid(value.Lightroom) && workflowValid(value.Snapseed) && workflowValid(value.Photomator) && renderValid(value.Render)
}

// reviewValid 检查value的两个最多六条字符串列表；合法空列表保持[]。
func reviewValid(value *reviewDTO) bool {
	if value == nil || value.Verdict == nil || value.Next == nil || value.Improvements == nil || value.Regressions == nil || len(value.Improvements) > 6 || len(value.Regressions) > 6 {
		return false
	}
	for _, list := range [][]*string{value.Improvements, value.Regressions} {
		for _, item := range list {
			if item == nil {
				return false
			}
		}
	}
	return true
}

// NormalizeReport 对raw执行原持久报告Schema，返回剔除所有层级未知字段后的JSON。
// 接受无regions的旧Codex报告和parent=null的上传报告；损坏、缺失或非法值返回内部错误，不伪造报告。
func NormalizeReport(raw []byte) (json.RawMessage, error) {
	var header struct {
		Kind *string `json:"kind"`
	}
	if decodeReportJSON(raw, &header) != nil || header.Kind == nil {
		return nil, errReport
	}
	switch *header.Kind {
	case "codex":
		var value codexReportDTO
		if decodeReportJSON(raw, &value) != nil || value.Source == nil || !histogramValid(value.Original) || !planValid(value.Plan) {
			return nil, errReport
		}
		return reportJSON(value)
	case "upload":
		var value uploadReportDTO
		if decodeReportJSON(raw, &value) != nil || value.Source == nil || !histogramValid(value.Original) || !histogramValid(value.Edited) || !reviewValid(value.Review) || value.Parent == nil {
			return nil, errReport
		}
		if !bytes.Equal(bytes.TrimSpace(value.Parent), []byte("null")) {
			var parent *histogramDTO
			if decodeReportJSON(value.Parent, &parent) != nil || !histogramValid(parent) {
				return nil, errReport
			}
			normalized, e := reportJSON(parent)
			if e != nil {
				return nil, e
			}
			value.Parent = normalized
		}
		return reportJSON(value)
	default:
		return nil, errReport
	}
}

// decodeReportJSON 按固定报告DTO的精确json标签过滤raw，再解码到调用方提供的value指针。
// Go默认不区分字段大小写，原Zod区分；过滤避免Source等未知字段覆盖合法source。
func decodeReportJSON(raw []byte, value any) error {
	normalized, e := exactReportFields(raw, reflect.TypeOf(value).Elem())
	if e != nil {
		return e
	}
	return json.Unmarshal(normalized, value)
}

// exactReportFields 只遍历固定报告shape，不从输入创建类型或执行逻辑；所有未知键先丢弃。
// RawMessage保留parent/regions缺失与null语义，其实际已知形状由各自验证路径再次过滤。
func exactReportFields(raw json.RawMessage, shape reflect.Type) (json.RawMessage, error) {
	if shape == reflect.TypeOf(json.RawMessage(nil)) || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return raw, nil
	}
	for shape.Kind() == reflect.Pointer {
		shape = shape.Elem()
	}
	switch shape.Kind() {
	case reflect.Struct:
		var object map[string]json.RawMessage
		if e := json.Unmarshal(raw, &object); e != nil {
			return nil, e
		}
		result := make(map[string]json.RawMessage)
		for n := 0; n < shape.NumField(); n++ {
			field := shape.Field(n)
			tag := field.Tag.Get("json")
			name := strings.Split(tag, ",")[0]
			if name == "" || name == "-" {
				continue
			}
			value, exists := object[name]
			if !exists {
				continue
			}
			normalized, e := exactReportFields(value, field.Type)
			if e != nil {
				return nil, e
			}
			result[name] = normalized
		}
		return reportJSON(result)
	case reflect.Slice:
		var values []json.RawMessage
		if e := json.Unmarshal(raw, &values); e != nil {
			return nil, e
		}
		for n := range values {
			normalized, e := exactReportFields(values[n], shape.Elem())
			if e != nil {
				return nil, e
			}
			values[n] = normalized
		}
		return reportJSON(values)
	default:
		return raw, nil
	}
}
