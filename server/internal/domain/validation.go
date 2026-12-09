package domain

import "encoding/json"

// ValidationIssue 保留原 Zod 已知错误字段；数值边界指针区分有效 0 与缺失，不包含原始凭据或输入内容。
type ValidationIssue struct {
	// JSONPath 仅用于含数组下标的原协议路径；nil 时保留既有字符串路径，数字不能编码成字符串。
	JSONPath  []any    `json:"-"`
	Code      string   `json:"code"`
	Message   string   `json:"message"`
	Path      []string `json:"path"`
	Origin    string   `json:"origin,omitempty"`
	Expected  string   `json:"expected,omitempty"`
	Received  string   `json:"received,omitempty"`
	Format    string   `json:"format,omitempty"`
	Pattern   string   `json:"pattern,omitempty"`
	Minimum   *float64 `json:"minimum,omitempty"`
	Maximum   *float64 `json:"maximum,omitempty"`
	Inclusive *bool    `json:"inclusive,omitempty"`
	Note      string   `json:"note,omitempty"`
	Values    []string `json:"values,omitempty"`
	Keys      []string `json:"keys,omitempty"`
}

// MarshalJSON 保持既有 issue 字段；只有 JSONPath 明确给出时，才以含数字的原路径替代字符串路径。
func (issue ValidationIssue) MarshalJSON() ([]byte, error) {
	type plain ValidationIssue
	if issue.JSONPath == nil {
		return json.Marshal(plain(issue))
	}
	return json.Marshal(struct {
		plain
		Path []any `json:"path"`
	}{plain(issue), issue.JSONPath})
}

// ValidationFault 表示带完整 issues 的 DTO 校验失败，只有传输层编码为原 400 封套。
type ValidationFault struct{ Issues []ValidationIssue }

// Error 返回固定 ASCII 文案，不把未验证输入放进诊断消息。
func (f *ValidationFault) Error() string { return "Validation failed" }
