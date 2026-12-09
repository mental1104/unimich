package domain

import (
	"encoding/json"
	"strconv"
	"time"
)

// LicenseInput 为原许可写入 DTO，激活码只用于签名校验和原 metadata 存储，不写入运行日志。
type LicenseInput struct {
	LicenseKey    string `json:"licenseKey"`
	ActivationKey string `json:"activationKey"`
}

// JSONTruthy 保留 JavaScript 对 JSON 值的真值语义；空数组和空对象为真，缺失、null、false、0、空字符串为假。
func JSONTruthy(raw json.RawMessage) bool {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case float64:
		return v != 0
	default:
		return true
	}
}

// NormalizeUserLicense 模拟原 mapUserAdmin/getLicense 的对象展开与 Date.toJSON；无效日期编码为 null。
// raw 是存储的原 JSON；返回保留额外字段的独立对象，null 的异常处理由调用者完成。
func NormalizeUserLicense(raw json.RawMessage) json.RawMessage {
	fields := map[string]any{}
	var value any
	_ = json.Unmarshal(raw, &value)
	if object, ok := value.(map[string]any); ok {
		fields = object
	}
	if array, ok := value.([]any); ok {
		for i, v := range array {
			fields[strconv.Itoa(i)] = v
		}
	}
	if text, ok := value.(string); ok {
		for i, v := range text {
			fields[strconv.Itoa(i)] = string(v)
		}
	}
	var date any
	if activated, exists := fields["activatedAt"]; exists {
		switch v := activated.(type) {
		case nil:
			date = "1970-01-01T00:00:00.000Z"
		case string:
			for _, format := range []string{time.RFC3339Nano, "2006-01-02", "2006-01-02T15:04:05"} {
				if t, e := time.Parse(format, v); e == nil {
					date = t.UTC().Format("2006-01-02T15:04:05.000Z")
					break
				}
			}
		case float64:
			if v >= -8640000000000000 && v <= 8640000000000000 {
				date = time.UnixMilli(int64(v)).UTC().Format("2006-01-02T15:04:05.000Z")
			}
		case bool:
			var ms int64
			if v {
				ms = 1
			}
			date = time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z")
		}
	}
	fields["activatedAt"] = date
	result, _ := json.Marshal(fields)
	return result
}
