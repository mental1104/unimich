package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// smtpBoolean 对 raw 应用原 configBool 的真/假字符串转换，其余类型保留详细 DTO 问题；path 不含用户输入。
func smtpBoolean(raw json.RawMessage, path []any) (bool, []domain.ValidationIssue) {
	var value bool
	if json.Unmarshal(raw, &value) == nil && queueJSONType(raw) == "boolean" {
		return value, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil && (text == "true" || text == "false") {
		return text == "true", nil
	}
	return false, []domain.ValidationIssue{operationTypeIssue("boolean", raw, path)}
}

// smtpInput 根据 body 的原属性顺序校验 SMTP DTO，凭据只保留在返回值，不附加到错误或日志。
func smtpInput(body map[string]json.RawMessage) (domain.TestEmailInput, error) {
	input := domain.TestEmailInput{}
	issues := []domain.ValidationIssue{}
	enabled, more := smtpBoolean(body["enabled"], []any{"enabled"})
	input.Enabled = enabled
	issues = append(issues, more...)
	for _, field := range []string{"from", "replyTo"} {
		var value string
		if json.Unmarshal(body[field], &value) != nil || queueJSONType(body[field]) != "string" {
			issues = append(issues, operationTypeIssue("string", body[field], []any{field}))
		} else if field == "from" {
			input.From = value
		} else {
			input.ReplyTo = value
		}
	}
	raw := body["transport"]
	transport := map[string]json.RawMessage{}
	if queueJSONType(raw) != "object" || json.Unmarshal(raw, &transport) != nil {
		issues = append(issues, operationTypeIssue("object", raw, []any{"transport"}))
		return input, hlsValidation(issues)
	}
	for _, field := range []string{"ignoreCert", "host", "port", "secure", "username", "password"} {
		value := transport[field]
		path := []any{"transport", field}
		switch field {
		case "ignoreCert", "secure":
			parsed, more := smtpBoolean(value, path)
			issues = append(issues, more...)
			if field == "secure" {
				input.Transport.Secure = parsed
			} else {
				input.Transport.IgnoreCert = parsed
			}
		case "port":
			parsed, more := futoInteger(value, path, 0, 65535)
			issues = append(issues, more...)
			if len(more) == 0 {
				input.Transport.Port = int(parsed)
			}
		default:
			var parsed string
			if json.Unmarshal(value, &parsed) != nil || queueJSONType(value) != "string" {
				issues = append(issues, operationTypeIssue("string", value, path))
				continue
			}
			switch field {
			case "host":
				input.Transport.Host = parsed
			case "username":
				input.Transport.Username = parsed
			case "password":
				input.Transport.Password = parsed
			}
		}
	}
	return input, hlsValidation(issues)
}

// sendTestEmail 以已鉴权 actor 的当前用户信息发送 r 提供配置的实际测试邮件，verify 与 send 的错误边界保持原样。
func (s *Server) sendTestEmail(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	input, e := smtpInput(body)
	if e != nil {
		return e
	}
	id, e := s.testEmails.Send(r.Context(), actor, input)
	if e != nil {
		return faceError(e, "Failed to send test email admin")
	}
	writeJSON(w, 200, struct {
		MessageID string `json:"messageId"`
	}{id})
	return nil
}
