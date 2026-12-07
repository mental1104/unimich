package application

import (
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
	"strconv"
	"strings"
)

// facePoint 是图像坐标系中的浮点点，只有输出数据库/DTO 时才按原 Math.round/trunc 转成整数。
type facePoint struct{ x, y float64 }

// faceDimensions 依据 frame 原 EXIF 和 orientation 返回显示方向尺寸，缺任意维度时两维均为零。
func faceDimensions(frame domain.FaceFrame) (float64, float64) {
	w, h := frame.OriginalWidth, frame.OriginalHeight
	if w == 0 || h == 0 {
		return 0, 0
	}
	if frame.Orientation != nil {
		orientation, _ := strconv.ParseFloat(strings.TrimSpace(*frame.Orientation), 64)
		switch orientation {
		case 5, 6, 7, 8, -90, 90:
			w, h = h, w
		}
	}
	return float64(w), float64(h)
}

// transformFacePoints 依 edits 对 points 应用源 crop→rotate/mirror 流程；inverse 时反序旋转后再还原 crop 平移。
// width/height 是起始坐标空间，返回实际变换后的点和空间尺寸，不裁剪超出边界的框。
func transformFacePoints(points [2]facePoint, edits []domain.FaceEdit, width, height float64, inverse bool) ([2]facePoint, float64, float64) {
	var crop *domain.FaceEditParameters
	for _, edit := range edits {
		if edit.Action == "crop" {
			p := edit.Parameters
			crop = &p
			break
		}
	}
	if !inverse && crop != nil {
		for i := range points {
			points[i].x -= crop.X
			points[i].y -= crop.Y
		}
		width = crop.Width
		height = crop.Height
	}
	for offset := 0; offset < len(edits); offset++ {
		index := offset
		if inverse {
			index = len(edits) - 1 - offset
		}
		edit := edits[index]
		switch edit.Action {
		case "rotate":
			angle := edit.Parameters.Angle * math.Pi / 180
			if inverse {
				angle = -angle
			}
			sine, cosine := math.Sin(angle), math.Cos(angle)
			newWidth, newHeight := width, height
			if edit.Parameters.Angle == 90 || edit.Parameters.Angle == 270 {
				newWidth, newHeight = height, width
			}
			// 与 transformation-matrix 的 compose(Tnew,R,Told) 保持相同乘法顺序，保留边界小数舍入行为。
			tx := cosine*(-width/2) + (-sine)*(-height/2) + newWidth/2
			ty := sine*(-width/2) + cosine*(-height/2) + newHeight/2
			for i, p := range points {
				points[i] = facePoint{x: cosine*p.x + (-sine)*p.y + tx, y: sine*p.x + cosine*p.y + ty}
			}
			width, height = newWidth, newHeight
		case "mirror":
			for i := range points {
				if edit.Parameters.Axis == "horizontal" {
					points[i].x = width - points[i].x
				} else {
					points[i].y = height - points[i].y
				}
			}
		}
	}
	if inverse && crop != nil {
		for i := range points {
			points[i].x += crop.X
			points[i].y += crop.Y
		}
	}
	return points, width, height
}

// displayedFaceBox 将 box 从原图空间映射至 frame 当前编辑空间；没有编辑时逐字段保留原框。
func displayedFaceBox(box domain.FaceBox, frame domain.FaceFrame) domain.FaceBox {
	if len(frame.Edits) == 0 {
		return box
	}
	width, height := faceDimensions(frame)
	points := [2]facePoint{{float64(box.X1) * width / float64(box.ImageWidth), float64(box.Y1) * height / float64(box.ImageHeight)}, {float64(box.X2) * width / float64(box.ImageWidth), float64(box.Y2) * height / float64(box.ImageHeight)}}
	points, width, height = transformFacePoints(points, frame.Edits, width, height, false)
	return domain.FaceBox{ImageWidth: width, ImageHeight: height, X1: math.Trunc(math.Min(points[0].x, points[1].x)), X2: math.Trunc(math.Max(points[0].x, points[1].x)), Y1: math.Trunc(math.Min(points[0].y, points[1].y)), Y2: math.Trunc(math.Max(points[0].y, points[1].y))}
}

// originalFaceBox 将 input 预览框还原为 frame 原图整数坐标；只在有编辑时要求完整 EXIF/派生尺寸。
func originalFaceBox(input domain.FaceCreate, frame domain.FaceFrame) (domain.FaceBox, error) {
	points := [2]facePoint{{float64(input.X), float64(input.Y)}, {float64(input.X) + float64(input.Width), float64(input.Y) + float64(input.Height)}}
	width, height := float64(input.ImageWidth), float64(input.ImageHeight)

	if len(frame.Edits) == 0 {
		return domain.FaceBox{ImageWidth: width, ImageHeight: height, X1: points[0].x, X2: points[1].x, Y1: points[0].y, Y2: points[1].y}, nil
	}
	if len(frame.Edits) > 0 {
		if frame.Width == 0 || frame.Height == 0 || frame.OriginalWidth == 0 || frame.OriginalHeight == 0 {
			return domain.FaceBox{}, fault(domain.Invalid, "Asset does not have valid dimensions")
		}
		scale := float64(frame.Width) / float64(input.ImageWidth)
		for i := range points {
			points[i].x *= scale
			points[i].y *= scale
		}
		points, _, _ = transformFacePoints(points, frame.Edits, float64(frame.Width), float64(frame.Height), true)
		w, h := faceDimensions(frame)
		width, height = w, h
	}
	return domain.FaceBox{ImageWidth: width, ImageHeight: height, X1: math.Floor(math.Min(points[0].x, points[1].x) + 0.5), X2: math.Floor(math.Max(points[0].x, points[1].x) + 0.5), Y1: math.Floor(math.Min(points[0].y, points[1].y) + 0.5), Y2: math.Floor(math.Max(points[0].y, points[1].y) + 0.5)}, nil
}
