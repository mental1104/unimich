package domain

// Partner 是方向已确定的对端资料及收件人的时间线偏好；保留原 JSON 嵌套时间文本。
type Partner struct {
	User               User
	ProfileChangedText string
	InTimeline         bool
}
