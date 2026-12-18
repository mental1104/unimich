package domain

// SharedIndexItem 只含接收者已经能在共享媒体中查看的地点和机型，以及单独授权的人物引用。
// 不传文件路径、设备序列号、OCR、相册所有者的反馈、人物姓名或人脸框。
type SharedIndexItem struct {
	ID        string   `json:"id"`
	Owner     string   `json:"owner"`
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
	City      *string  `json:"city,omitempty"`
	State     *string  `json:"state,omitempty"`
	Country   *string  `json:"country,omitempty"`
	Make      *string  `json:"make,omitempty"`
	Model     *string  `json:"model,omitempty"`
	LensModel *string  `json:"lensModel,omitempty"`
	People    []string `json:"people,omitempty"`
	Themes    []string `json:"themes,omitempty"`
}
