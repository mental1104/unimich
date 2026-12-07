package httpapi

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// identityObject 读取r的原DTO对象，错误保留根路径明细；不读取鉴权秘密，不接受非对象代替空更新。
func identityObject(r *http.Request) (map[string]json.RawMessage, error) {
	var raw json.RawMessage
	if err := decode(r, &raw); err != nil {
		return nil, err
	}
	if queueJSONType(raw) != "object" {
		return nil, hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	return fields, nil
}

// pinInput 按mode(create/update/delete/unlock)读取r的原PIN字段，返回累积且有序的类型/格式错误。
// create仅接受pinCode；其他模式允许可选password，只有update要求newPinCode，未知属性全部剥离。
func pinInput(r *http.Request, mode string) (pinBody, error) {
	fields, err := identityObject(r)
	if err != nil {
		return pinBody{}, err
	}
	var body pinBody
	issues := []domain.ValidationIssue{}
	// 顺序来自原Zod shape：pinCode、password，再追加newPinCode。
	for _, name := range []string{"pinCode", "password", "newPinCode"} {
		if mode == "create" && name != "pinCode" || mode != "update" && name == "newPinCode" {
			continue
		}
		raw, present := fields[name]
		required := name == "pinCode" && mode == "create" || name == "newPinCode" && mode == "update"
		if !present && !required {
			continue
		}
		if queueJSONType(raw) != "string" {
			issues = append(issues, operationTypeIssue("string", raw, []any{name}))
			continue
		}
		var value string
		_ = json.Unmarshal(raw, &value)
		if name != "password" && !validPIN(value) {
			issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "regex", Pattern: `/^\d{6}$/`, JSONPath: []any{name}, Message: `Invalid string: must match pattern /^\d{6}$/`})
		}
		switch name {
		case "pinCode":
			body.PIN = &value
		case "password":
			body.Password = &value
		case "newPinCode":
			body.Next = &value
		}
	}
	return body, hlsValidation(issues)
}

// keyInput 按create区分必填/可选permissions；对name、数组下标和最小长度保留原公开错误，不回显未知权限输入。
func keyInput(r *http.Request, create bool) (domain.APIKeyPatch, error) {
	fields, err := identityObject(r)
	if err != nil {
		return domain.APIKeyPatch{}, err
	}
	var patch domain.APIKeyPatch
	issues := []domain.ValidationIssue{}
	if raw, present := fields["name"]; present {
		if queueJSONType(raw) != "string" {
			issues = append(issues, operationTypeIssue("string", raw, []any{"name"}))
		} else {
			var value string
			_ = json.Unmarshal(raw, &value)
			patch.Name = &value
		}
	}
	if raw, present := fields["permissions"]; present || create {
		if queueJSONType(raw) != "array" {
			issues = append(issues, operationTypeIssue("array", raw, []any{"permissions"}))
		} else {
			var entries []json.RawMessage
			_ = json.Unmarshal(raw, &entries)
			patch.Permissions = make([]string, 0, len(entries))
			for i, entry := range entries {
				var value string
				if json.Unmarshal(entry, &value) != nil || !slices.Contains(wirePermissions, value) {
					issues = append(issues, operationEnumIssue(wirePermissions, []any{"permissions", i}))
					continue
				}
				patch.Permissions = append(patch.Permissions, value)
			}
			if len(entries) == 0 {
				minimum, yes := float64(1), true
				issues = append(issues, domain.ValidationIssue{Origin: "array", Code: "too_small", Minimum: &minimum, Inclusive: &yes, JSONPath: []any{"permissions"}, Message: "Too small: expected array to have >=1 items"})
			}
		}
	}
	return patch, hlsValidation(issues)
}

// sessionPendingInput 读取r中唯一可更新的会话字段；显式null/错类型返回完整问题，省略返回nil供业务层保留空更新错误。
func sessionPendingInput(r *http.Request) (*bool, error) {
	fields, err := identityObject(r)
	if err != nil {
		return nil, err
	}
	raw, present := fields["isPendingSyncReset"]
	if !present {
		return nil, nil
	}
	if queueJSONType(raw) != "boolean" {
		return nil, hlsValidation([]domain.ValidationIssue{operationTypeIssue("boolean", raw, []any{"isPendingSyncReset"})})
	}
	var value bool
	_ = json.Unmarshal(raw, &value)
	return &value, nil
}
