package domain

// PrefixSuggestion 是候选归属，不代表已经命中规则，也不授权改名或移动原片。
type PrefixSuggestion struct {
	ID       string  `json:"id"`
	PresetID string  `json:"presetId"`
	Score    float64 `json:"score"`
	Margin   float64 `json:"margin"`
}
