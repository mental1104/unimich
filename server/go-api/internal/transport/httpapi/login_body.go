package httpapi

import (
	"encoding/json"
	"net/http"
	"regexp"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// loginEmailPattern 沿原toEmail的Unicode HTML5邮箱规则，不额外修剪空白或接受显示名。
const loginEmailPattern = "^[\\p{L}\\p{M}\\p{N}.!#$%&'*+/=?^_`{|}~-]+@[\\p{L}\\p{N}](?:[\\p{L}\\p{M}\\p{N}-]{0,61}[\\p{L}\\p{M}\\p{N}])?(?:\\.[\\p{L}\\p{N}](?:[\\p{L}\\p{M}\\p{N}-]{0,61}[\\p{L}\\p{M}\\p{N}])?)*$"

var loginEmailRegexp = regexp.MustCompile(loginEmailPattern)

// loginCredentials 校验r的统一JSON视图；表单重复字段仍是数组，不能静默取首项进行登录。
// 返回原Unicode小写邮箱和未修剪密码；失败携带原Zod字段顺序与类型明细，不回显凭据。
func loginCredentials(r *http.Request) (string, string, error) {
	var raw json.RawMessage
	if err := decode(r, &raw); err != nil {
		return "", "", err
	}
	if queueJSONType(raw) != "object" {
		return "", "", hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	email, password, issues := credentialIssues(fields)
	if err := hlsValidation(issues); err != nil {
		return "", "", err
	}
	return email, password, nil
}

// credentialIssues 按原Schema顺序检查fields的邮箱和密码，返回Unicode小写邮箱、原密码及完整问题，不回显凭据。
func credentialIssues(fields map[string]json.RawMessage) (string, string, []domain.ValidationIssue) {
	issues := []domain.ValidationIssue{}
	var email, password string
	value := fields["email"]
	kind := queueJSONType(value)
	if kind != "string" {
		if kind == "array" || kind == "null" {
			kind = "object"
		}
		issue := operationTypeIssue("string", value, []any{"email"})
		issue.Message = "Invalid input: expected email, received " + kind
		issues = append(issues, issue)
	} else {
		_ = json.Unmarshal(value, &email)
		if !loginEmailRegexp.MatchString(email) {
			issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "email", Pattern: "/" + loginEmailPattern + "/u", JSONPath: []any{"email"}, Message: "Invalid input: expected email, received string"})
		}
	}
	value = fields["password"]
	if queueJSONType(value) != "string" {
		issues = append(issues, operationTypeIssue("string", value, []any{"password"}))
	} else {
		_ = json.Unmarshal(value, &password)
	}
	return cases.Lower(language.Und).String(email), password, issues
}
