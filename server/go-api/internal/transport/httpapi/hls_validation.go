package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
	"net/http"
	"strings"
)

// hlsIssues 从 err 提取明确的校验明细，不把未知内部异常伪装为 DTO 错误。
func hlsIssues(err error) []domain.ValidationIssue {
	if err == nil {
		return nil
	}
	if value, ok := err.(*domain.ValidationFault); ok {
		return value.Issues
	}
	return nil
}

// hlsValidation 包装有序 issues；空列表表示成功，保留多个参数同时失败的原顺序。
func hlsValidation(issues []domain.ValidationIssue) error {
	if len(issues) == 0 {
		return nil
	}
	return &domain.ValidationFault{Issues: issues}
}

// hlsUUIDs 按字段顺序检查 r 的原 v4 UUID 参数，返回源 UUID 格式错误，不回显输入。
func hlsUUIDs(r *http.Request, fields ...string) error {
	issues := []domain.ValidationIssue{}
	for _, field := range fields {
		if !validID(chi.URLParam(r, field)) {
			issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "uuid", Pattern: "/^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-4[0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12})$/", Path: []string{field}, Message: "Invalid UUID"})
		}
	}
	return hlsValidation(issues)
}

// hlsNumericIssue 为 path/value 的原数值规则返回精确已知问题；integer 使用 Zod safeint，再应用非负限制。
func hlsNumericIssue(path string, value float64, integer bool) error {
	issue := domain.ValidationIssue{Path: []string{path}}
	zero, maxSafe, yes := float64(0), float64(9007199254740991), true
	switch {
	case math.IsNaN(value):
		issue.Code = "invalid_type"
		issue.Expected = "number"
		issue.Received = "NaN"
		issue.Message = "Invalid input: expected number, received NaN"
	case math.IsInf(value, 0):
		issue.Code = "invalid_type"
		issue.Expected = "number"
		issue.Received = "Infinity"
		issue.Message = "Invalid input: expected number, received number"
	case integer && math.Trunc(value) != value:
		issue.Code = "invalid_type"
		issue.Expected = "int"
		issue.Format = "safeint"
		issue.Message = "Invalid input: expected int, received number"
	case integer && value > maxSafe:
		issue.Code = "too_big"
		issue.Maximum = &maxSafe
		issue.Origin = "int"
		issue.Inclusive = &yes
		issue.Note = "Integers must be within the safe integer range."
		issue.Message = "Too big: expected int to be <=9007199254740991"
	case value < 0:
		issue.Code = "too_small"
		issue.Minimum = &zero
		issue.Origin = "number"
		issue.Inclusive = &yes
		issue.Message = "Too small: expected number to be >=0"
	default:
		return nil
	}
	return &domain.ValidationFault{Issues: []domain.ValidationIssue{issue}}
}

// hlsFilenameIssue 保留原正则的错误类型/文案/模式；filename 只用于匹配，不放进封套。
func hlsFilenameIssue(filename string) error {
	if hlsSegmentName.MatchString(filename) {
		return nil
	}
	return &domain.ValidationFault{Issues: []domain.ValidationIssue{{Origin: "string", Code: "invalid_format", Format: "regex", Pattern: `/^(init\.mp4|seg_\d+\.m4s)$/`, Path: []string{"filename"}, Message: "Invalid HLS segment filename"}}}
}

// hlsHeaderValue 将重复 HTTP 头按 Node 的合并规则送入同一数值校验。
func hlsHeaderValue(values []string) string { return strings.Join(values, ", ") }
