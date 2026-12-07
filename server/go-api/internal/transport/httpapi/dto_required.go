package httpapi

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// inputRequirement 描述手写RawMessage DTO中明确必填的字段；Nullable只允许显式null，不允许字段缺失。
type inputRequirement struct {
	Name, Type string
	Choices    []string
	Nullable   bool
	Label      string
}

// requiredInput 校验object中按源DTO顺序列出的必填字段，返回完整字段问题；长度、范围及资源规则仍由调用者验证。
func requiredInput(object map[string]json.RawMessage, fields ...inputRequirement) error {
	issues := []domain.ValidationIssue{}
	for _, field := range fields {
		raw, present := object[field.Name]
		path := []any{field.Name}
		if present && field.Nullable && queueJSONType(raw) == "null" {
			continue
		}
		if len(field.Choices) > 0 {
			var text string
			if json.Unmarshal(raw, &text) != nil || !oneOf(text, field.Choices...) {
				issues = append(issues, operationEnumIssue(field.Choices, path))
			}
			continue
		}
		if queueJSONType(raw) != field.Type {
			issue := operationTypeIssue(field.Type, raw, path)
			if field.Label != "" {
				received := queueJSONType(raw)
				if received == "array" || received == "null" {
					received = "object"
				}
				issue.Message = "Invalid input: expected " + field.Label + ", received " + received
			}
			issues = append(issues, issue)
		}
	}
	if len(issues) > 0 {
		return hlsValidation(issues)
	}
	return nil
}

// requiredQuery 保留重复键为数组，按原Query DTO校验r的必填字段；未知查询键不参与此边界。
func requiredQuery(r *http.Request, fields ...inputRequirement) error {
	object := map[string]json.RawMessage{}
	for key, values := range r.URL.Query() {
		var value any = values
		if len(values) == 1 {
			value = values[0]
		}
		object[key], _ = json.Marshal(value)
	}
	return requiredInput(object, fields...)
}

// dtoRequiredIssues 校验明确标注的输入字段，保留DTO声明顺序；只补充类型/必填/枚举，不替代各业务约束。
// data已经通过JSON语法门禁，target来自当前具体Go DTO，path只由字段名及实际数组下标组成。
func dtoRequiredIssues(data json.RawMessage, target reflect.Type, path []any) []domain.ValidationIssue {
	for target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	if target == reflect.TypeOf(json.RawMessage{}) {
		return nil
	}
	if target.Kind() == reflect.Struct {
		marked := false
		for i := 0; i < target.NumField(); i++ {
			f := target.Field(i)
			if f.Tag.Get("required") == "true" || f.Tag.Get("enum") != "" {
				marked = true
				break
			}
		}
		if !marked {
			return nil
		}
		if queueJSONType(data) != "object" {
			return []domain.ValidationIssue{operationTypeIssue("object", data, path)}
		}
		var object map[string]json.RawMessage
		_ = json.Unmarshal(data, &object)
		issues := []domain.ValidationIssue{}
		for i := 0; i < target.NumField(); i++ {
			field := target.Field(i)
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			raw, present := object[name]
			required := field.Tag.Get("required") == "true"
			choices := field.Tag.Get("enum")
			if !required && choices == "" {
				continue
			}
			if !present && !required {
				continue
			}
			fieldPath := append(append([]any{}, path...), name)
			if present && field.Tag.Get("nullable") == "true" && queueJSONType(raw) == "null" {
				continue
			}
			if choices != "" {
				var value string
				values := strings.Split(choices, "|")
				if json.Unmarshal(raw, &value) != nil || !oneOf(value, values...) {
					issues = append(issues, operationEnumIssue(values, fieldPath))
				}
				continue
			}
			t := field.Type
			for t.Kind() == reflect.Pointer {
				t = t.Elem()
			}
			expected := field.Tag.Get("jsType")
			if expected == "" {
				switch t.Kind() {
				case reflect.String:
					expected = "string"
				case reflect.Bool:
					expected = "boolean"
				case reflect.Slice, reflect.Array:
					expected = "array"
				case reflect.Int, reflect.Int32, reflect.Int64, reflect.Float32, reflect.Float64:
					expected = "number"
				case reflect.Struct, reflect.Map:
					expected = "object"
				}
			}
			if expected != "" && queueJSONType(raw) != expected {
				issue := operationTypeIssue(expected, raw, fieldPath)
				if label := field.Tag.Get("expectedLabel"); label != "" {
					received := queueJSONType(raw)
					if received == "array" || received == "null" {
						received = "object"
					}
					issue.Message = "Invalid input: expected " + label + ", received " + received
				}
				issues = append(issues, issue)
				continue
			}
			if expected == "array" && t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.String {
				var values []json.RawMessage
				_ = json.Unmarshal(raw, &values)
				for index, value := range values {
					itemPath := append(append([]any{}, fieldPath...), index)
					if queueJSONType(value) != "string" {
						issues = append(issues, operationTypeIssue("string", value, itemPath))
					}
				}
			}
		}
		return issues
	}
	// 根数组DTO同样保留原invalid_type，而不是在json.Unmarshal后丢失路径和类型。
	if target.Kind() == reflect.Slice && target.Elem().Kind() != reflect.Uint8 && queueJSONType(data) != "array" {
		return []domain.ValidationIssue{operationTypeIssue("array", data, path)}
	}
	return nil
}
