package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// signupRegistration 读取r的原SignUpSchema；只接受email/password/name，未知管理属性剥离，空字符串不加额外限制。
// 返回校验后的注册值或累积的原字段明细；setup门禁由调用方在本函数前执行，不在此访问数据库。
func signupRegistration(r *http.Request) (application.Registration, error) {
	var raw json.RawMessage
	if err := decode(r, &raw); err != nil {
		return application.Registration{}, err
	}
	if queueJSONType(raw) != "object" {
		return application.Registration{}, hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	email, password, issues := credentialIssues(fields)
	var name string
	if queueJSONType(fields["name"]) != "string" {
		issues = append(issues, operationTypeIssue("string", fields["name"], []any{"name"}))
	} else {
		_ = json.Unmarshal(fields["name"], &name)
	}
	if err := hlsValidation(issues); err != nil {
		return application.Registration{}, err
	}
	return application.Registration{Email: email, Password: password, Name: name}, nil
}
