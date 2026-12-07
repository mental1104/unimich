package domain

import "time"

// OCRBox 是原可见识别行的公开四边形与置信度；框可因编辑超出 [0,1]，不擅自裁剪或排序。
type OCRBox struct {
	// 原服务直接 spread 数据库行，虽然 OpenAPI 未列出，这三个实际响应字段仍须保留。
	Visible   bool      `json:"isVisible"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdateID  string    `json:"updateId"`
	ID        string    `json:"id"`
	AssetID   string    `json:"assetId"`
	Text      string    `json:"text"`
	BoxScore  float64   `json:"boxScore"`
	TextScore float64   `json:"textScore"`
	X1        float64   `json:"x1"`
	Y1        float64   `json:"y1"`
	X2        float64   `json:"x2"`
	Y2        float64   `json:"y2"`
	X3        float64   `json:"x3"`
	Y3        float64   `json:"y3"`
	X4        float64   `json:"x4"`
	Y4        float64   `json:"y4"`
}
