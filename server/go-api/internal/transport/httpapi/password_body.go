package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// passwordChangeInput 按原ChangePasswordSchema读取r，返回旧/新密码或完整字段问题，不回显凭据。
// invalidateSessions虽然在原监听器中不影响撤销行为，仍必须按原DTO验证可选布尔类型。
func passwordChangeInput(r *http.Request) (string, string, error) {
	var raw json.RawMessage
	if err := decode(r, &raw); err != nil {
		return "", "", err
	}
	if queueJSONType(raw) != "object" {
		return "", "", hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	var old, next string
	issues := []domain.ValidationIssue{}
	if queueJSONType(fields["password"]) != "string" {
		issues = append(issues, operationTypeIssue("string", fields["password"], []any{"password"}))
	} else {
		_ = json.Unmarshal(fields["password"], &old)
	}
	if queueJSONType(fields["newPassword"]) != "string" {
		issues = append(issues, operationTypeIssue("string", fields["newPassword"], []any{"newPassword"}))
		// 原Zod minLength的when独立检查length：类型已错的数组/带数值length对象仍可能追加长度问题。
		switch queueJSONType(fields["newPassword"]) {
		case "array":
			var entries []json.RawMessage
			_ = json.Unmarshal(fields["newPassword"], &entries)
			if len(entries) < 8 {
				issues = append(issues, passwordMinimumIssue("array"))
			}
		case "object":
			var object map[string]json.RawMessage
			_ = json.Unmarshal(fields["newPassword"], &object)
			if queueJSONType(object["length"]) == "number" {
				var number json.Number
				_ = json.Unmarshal(object["length"], &number)
				length, _ := number.Float64()
				if length < 8 {
					issues = append(issues, passwordMinimumIssue("unknown"))
				}
			}
		}
	} else {
		_ = json.Unmarshal(fields["newPassword"], &next)
		// JS字符串长度是UTF-16单位；达到最小值后即可停止，不按UTF-8字节或Unicode码点数量判断。
		units := 0
		for _, c := range next {
			units++
			if c > 0xffff {
				units++
			}
			if units >= 8 {
				break
			}
		}
		if units < 8 {
			issues = append(issues, passwordMinimumIssue("string"))
		}
	}
	if value, present := fields["invalidateSessions"]; present && queueJSONType(value) != "boolean" {
		issues = append(issues, operationTypeIssue("boolean", value, []any{"invalidateSessions"}))
	}
	if err := hlsValidation(issues); err != nil {
		return "", "", err
	}
	return old, next, nil
}

// passwordMinimumIssue 为原minLength的实际输入origin返回固定错误；不把数组内容或对象属性值回显。
func passwordMinimumIssue(origin string) domain.ValidationIssue {
	minimum, yes := float64(8), true
	message := "Too small: expected unknown to be >=8"
	if origin == "string" {
		message = "Too small: expected string to have >=8 characters"
	}
	if origin == "array" {
		message = "Too small: expected array to have >=8 items"
	}
	return domain.ValidationIssue{Origin: origin, Code: "too_small", Minimum: &minimum, Inclusive: &yes, JSONPath: []any{"newPassword"}, Message: message}
}
