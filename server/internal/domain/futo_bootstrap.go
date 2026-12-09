package domain

// FutoBootstrapError 保存本代实际启动错误的遥测形状；Stack 来自 Go 运行栈，不冒充上游 JS 位置。
type FutoBootstrapError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Stack   string `json:"stack"`
}
