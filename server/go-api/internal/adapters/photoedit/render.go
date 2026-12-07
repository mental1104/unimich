package photoedit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// validateAdjustments 复用原报告的固定render Schema约束；新生成结果必须有非nil regions，旧报告读取不受影响。
func validateAdjustments(adjustments domain.PhotoEditRender) error {
	raw, e := domain.FutoJSON(adjustments)
	if e != nil {
		return e
	}
	var value *renderDTO
	if decodeReportJSON(raw, &value) != nil || !renderValid(value) || value.Regions == nil {
		return errors.New("invalid photo edit render")
	}
	return nil
}

// svgNumber 编码有限value为原JS字符串形式的数值，零的符号不进入SVG；调用者必须先完成Schema验证。
func svgNumber(value float64) string {
	if value == 0 {
		return "0"
	}
	raw, _ := json.Marshal(value)
	return string(raw)
}

// fixedDigits 复现原Number.toFixed的十进制舍入；value须有限，digits仅供本包1/2位显示使用。
// 精确二进制中点向绝对值较大方向，负的小数仍可显示-0.00，实际负零显示0.00。
func fixedDigits(value float64, digits int) string {
	if math.Abs(value) >= 1e21 {
		return svgNumber(value)
	}
	negative := value < 0
	value = math.Abs(value)
	scale := int64(1)
	for range digits {
		scale *= 10
	}
	ratio := new(big.Rat).SetFloat64(value)
	ratio.Mul(ratio, big.NewRat(scale, 1))
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(ratio.Num(), ratio.Denom(), remainder)
	if new(big.Int).Lsh(remainder, 1).Cmp(ratio.Denom()) >= 0 {
		quotient.Add(quotient, big.NewInt(1))
	}
	text := quotient.String()
	if len(text) <= digits {
		text = strings.Repeat("0", digits+1-len(text)) + text
	}
	if digits > 0 {
		text = text[:len(text)-digits] + "." + text[len(text)-digits:]
	}
	if negative {
		text = "-" + text
	}
	return text
}

// annotationLabel 保存已放置图例的中心/顶部/宽度，碰撞选择维持原候选顺序。
type annotationLabel struct{ x, y, width float64 }

// annotationSVG 按原固定模板构造标注；width/height来自真实模型输入，adjustments须满足原新方案Schema。
// 返回独立SVG字节或约束错误；只使用固定英文标签和数值，绝不将模型target/自由文本拼进XML。
func annotationSVG(width, height int, adjustments domain.PhotoEditRender) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, errors.New("invalid annotation dimensions")
	}
	if e := validateAdjustments(adjustments); e != nil {
		return nil, e
	}
	w, h := float64(width), float64(height)
	left, top := math.Floor(w*adjustments.Crop.Left/100), math.Floor(h*adjustments.Crop.Top/100)
	keptWidth := w - left - math.Floor(w*adjustments.Crop.Right/100)
	keptHeight := h - top - math.Floor(h*adjustments.Crop.Bottom/100)
	line := math.Max(1, math.Max(w, h)/400)
	font := math.Min(w/20, math.Min(h/8, math.Max(5, math.Max(w, h)/42)))
	var marks strings.Builder
	labels := make([]annotationLabel, 0, len(adjustments.Regions)+2)
	// label仅定位固定图例，使用原UTF-16长度和碰撞候选顺序；回调同步修改本次局部marks/labels。
	label := func(x float64, rows []float64, text string) {
		labelWidth := (float64(len(utf16.Encode([]rune(text))))*0.65 + 1) * font
		center := math.Max(labelWidth/2+line, math.Min(w-labelWidth/2-line, x))
		tops := make([]float64, len(rows))
		for index, y := range rows {
			tops[index] = math.Max(line, math.Min(h-1.5*font-line, y))
		}
		chosen := tops[0]
		for _, y := range tops {
			available := true
			for _, other := range labels {
				if !(math.Abs(other.x-center) > (other.width+labelWidth)/2 || math.Abs(other.y-y) > 1.6*font) {
					available = false
					break
				}
			}
			if available {
				chosen = y
				break
			}
		}
		labels = append(labels, annotationLabel{center, chosen, labelWidth})
		fmt.Fprintf(&marks, `<rect x="%s" y="%s" width="%s" height="%s" rx="%s" fill="#111827" fill-opacity="0.92"/><text x="%s" y="%s" text-anchor="middle" fill="white">%s</text>`, svgNumber(center-labelWidth/2), svgNumber(chosen), svgNumber(labelWidth), svgNumber(1.5*font), svgNumber(font/4), svgNumber(center), svgNumber(chosen+1.08*font), text)
	}
	if keptWidth != w || keptHeight != h {
		fmt.Fprintf(&marks, `<path fill="#030712" fill-opacity="0.58" fill-rule="evenodd" d="M0 0H%sV%sH0Z M%s %sh%sv%sh%sZ"/><rect x="%s" y="%s" width="%s" height="%s" fill="none" stroke="white" stroke-width="%s" stroke-dasharray="%s %s"/>`, svgNumber(w), svgNumber(h), svgNumber(left), svgNumber(top), svgNumber(keptWidth), svgNumber(keptHeight), svgNumber(-keptWidth), svgNumber(left), svgNumber(top), svgNumber(keptWidth), svgNumber(keptHeight), svgNumber(line), svgNumber(3*line), svgNumber(2*line))
		label(left+keptWidth/2, []float64{top + line}, "CROP · KEEP")
	}
	for index, region := range adjustments.Regions {
		x, y := w*region.X/100, h*region.Y/100
		rw, rh := w*math.Min(region.Width, 100-region.X)/100, h*math.Min(region.Height, 100-region.Y)/100
		color := "#67e8f9"
		if region.Kind == "light" {
			color = "#fbbf24"
		}
		center := x + rw/2
		style := fmt.Sprintf(`fill="%s" fill-opacity="0.10" stroke="%s" stroke-width="%s"`, color, color, svgNumber(line))
		if region.Shape == "ellipse" {
			fmt.Fprintf(&marks, `<ellipse cx="%s" cy="%s" rx="%s" ry="%s" %s/>`, svgNumber(center), svgNumber(y+rh/2), svgNumber(rw/2), svgNumber(rh/2), style)
		} else {
			fmt.Fprintf(&marks, `<rect x="%s" y="%s" width="%s" height="%s" %s/>`, svgNumber(x), svgNumber(y), svgNumber(rw), svgNumber(rh), style)
		}
		ev := ""
		if region.Exposure != 0 {
			sign := ""
			if region.Exposure > 0 {
				sign = "+"
			}
			ev = " " + sign + fixedDigits(region.Exposure, 2) + " EV"
		}
		label(center, []float64{y + rh - font/2, y - font, y + rh + font, y - 2.5*font}, strconv.Itoa(index+1)+" "+strings.ToUpper(region.Kind)+ev)
	}
	if adjustments.Exposure != 0 {
		sign := ""
		if adjustments.Exposure > 0 {
			sign = "+"
		}
		label(w/2, []float64{h - 2*font, h - 4*font}, "GLOBAL "+sign+fixedDigits(adjustments.Exposure, 2)+" EV")
	}
	return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" font-family="sans-serif" font-weight="bold" font-size="%s">%s</svg>`, svgNumber(w), svgNumber(h), svgNumber(font), marks.String())), nil
}

// SaveRender 在ctx下读取ownerID/id的original-input.jpg，保存真实JPEG和Go固定SVG生成的标注PNG。
// 失败保留版本与原片，不清空历史；调用方负责把该版本置failed，成功后再生成预览与报告。
func (s *Files) SaveRender(ctx context.Context, ownerID, id string, adjustments domain.PhotoEditRender) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := validateAdjustments(adjustments); e != nil {
		return e
	}
	if _, e := s.path(ownerID, id, "original-input.jpg"); e != nil {
		return e
	}
	root, e := os.OpenRoot(s.Root)
	if e != nil {
		return e
	}
	defer root.Close()
	directory := filepath.Join(ownerID, id)
	input, e := root.Open(filepath.Join(directory, "original-input.jpg"))
	if e != nil {
		return e
	}
	defer input.Close()
	raw, e := runImage(ctx, imageProcessInput{operation: imageInspect, input: input})
	if e != nil {
		return e
	}
	var metadata domain.PhotoEditImageInfo
	if e = json.Unmarshal(raw, &metadata); e != nil {
		return e
	}
	svg, e := annotationSVG(metadata.Width, metadata.Height, adjustments)
	if e != nil {
		return e
	}
	options := make([]string, 0, 8+len(adjustments.Regions)*6)
	for _, number := range []float64{adjustments.Crop.Left, adjustments.Crop.Top, adjustments.Crop.Right, adjustments.Crop.Bottom, adjustments.Exposure, adjustments.Warmth, adjustments.Contrast, adjustments.Saturation} {
		options = append(options, strconv.FormatFloat(number, 'g', -1, 64))
	}
	for _, region := range adjustments.Regions {
		options = append(options, region.Shape)
		for _, number := range []float64{region.X, region.Y, region.Width, region.Height, region.Exposure} {
			options = append(options, strconv.FormatFloat(number, 'g', -1, 64))
		}
	}
	image, e := root.OpenFile(filepath.Join(directory, "image.jpg"), os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0666)
	if e != nil {
		return e
	}
	_, processError := runImage(ctx, imageProcessInput{operation: imageRender, input: input, output: image, options: options})
	closeError := image.Close()
	if processError != nil {
		return processError
	}
	if closeError != nil {
		return closeError
	}
	overlay, e := temporaryImage(ctx, svg)
	if e != nil {
		return e
	}
	defer func() { _ = overlay.Close(); _ = os.Remove(overlay.Name()) }()
	annotation, e := root.OpenFile(filepath.Join(directory, "annotation.png"), os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0666)
	if e != nil {
		return e
	}
	_, processError = runImage(ctx, imageProcessInput{operation: imageAnnotation, input: input, output: annotation, overlay: overlay})
	closeError = annotation.Close()
	if processError != nil {
		return processError
	}
	return closeError
}
