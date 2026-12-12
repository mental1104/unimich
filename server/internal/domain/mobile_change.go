package domain

// MobileChange 只携带索引失效提示。详情及缩略图仍由已鉴权的原 API 提供。
type MobileChange struct {
	Owner    string `json:"-"`
	Revision string `json:"-"`
	ID       string `json:"id"`
	Month    string `json:"month,omitempty"`
}
