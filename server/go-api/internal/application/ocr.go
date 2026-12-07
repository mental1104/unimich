package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"strings"
)

// OCR 读取真实识别结果并按原编辑语义投影，不改变文字、置信度、原片或识别表。
type OCR struct {
	store ports.OCRStore
	read  *AssetRead
}

// NewOCR 为 store/read 装配只读用例，连接与文件生命周期归上层。
func NewOCR(store ports.OCRStore, read *AssetRead) *OCR { return &OCR{store, read} }

// Get 在 ctx 下检查 actor 对 id 的 asset.read，再依原顺序读取 OCR 与 EXIF，返回编辑投影。
func (s *OCR) Get(ctx context.Context, actor domain.Actor, id string) ([]domain.OCRBox, error) {
	allowed, e := s.read.allowed(ctx, actor, id)
	if e != nil {
		return nil, e
	}
	if !allowed || strings.ToLower(id) != id {
		return nil, fault(domain.Invalid, "Not found or no asset.read access")
	}
	boxes, e := s.store.AssetOCR(ctx, id)
	if e != nil {
		return nil, e
	}
	frame, e := s.store.FaceFrame(ctx, id)
	if e != nil {
		return nil, e
	}
	if !frame.HasEXIF {
		return nil, fault(domain.Invalid, "Asset not found")
	}
	for i := range boxes {
		boxes[i] = displayedOCRBox(boxes[i], frame)
	}
	return boxes, nil
}

// displayedOCRBox 把 box 的原图归一化四角投影到 frame 的编辑空间，保留源旋转角度的四角重排和非有限数，不进行面孔式截断。
func displayedOCRBox(box domain.OCRBox, frame domain.FaceFrame) domain.OCRBox {
	if len(frame.Edits) == 0 {
		return box
	}
	width, height := faceDimensions(frame)
	first := [2]facePoint{{box.X1 * width, box.Y1 * height}, {box.X2 * width, box.Y2 * height}}
	last := [2]facePoint{{box.X3 * width, box.Y3 * height}, {box.X4 * width, box.Y4 * height}}
	first, currentWidth, currentHeight := transformFacePoints(first, frame.Edits, width, height, false)
	last, _, _ = transformFacePoints(last, frame.Edits, width, height, false)
	points := [4]facePoint{first[0], first[1], last[0], last[1]}
	order := [4]int{0, 1, 2, 3}
	for _, edit := range frame.Edits {
		if edit.Action == "rotate" {
			switch edit.Parameters.Angle {
			case 90:
				order = [4]int{3, 0, 1, 2}
			case 180:
				order = [4]int{2, 3, 0, 1}
			case 270:
				order = [4]int{1, 2, 3, 0}
			}
			break
		}
	}
	box.X1, box.Y1 = points[order[0]].x/currentWidth, points[order[0]].y/currentHeight
	box.X2, box.Y2 = points[order[1]].x/currentWidth, points[order[1]].y/currentHeight
	box.X3, box.Y3 = points[order[2]].x/currentWidth, points[order[2]].y/currentHeight
	box.X4, box.Y4 = points[order[3]].x/currentWidth, points[order[3]].y/currentHeight
	return box
}
