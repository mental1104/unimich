package application

import (
	"encoding/json"
	"github.com/adhocore/gronx"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

// configSchema 是冻结 Zod 输入 Schema 的 JSON 表示；不把运行期字段当作代码或动态处理器。
type configSchema struct {
	Ref              string                   `json:"$ref"`
	Type             any                      `json:"type"`
	Properties       map[string]*configSchema `json:"properties"`
	Required         []string                 `json:"required"`
	Defs             map[string]*configSchema `json:"$defs"`
	Items            *configSchema            `json:"items"`
	AnyOf            []*configSchema          `json:"anyOf"`
	Enum             []any                    `json:"enum"`
	Minimum, Maximum *float64
	MinItems         *int
	Format           string
	Pattern          string
	Default          json.RawMessage
}

// invalidConfig 返回 DTO 校验失败，不包括输入值，避免错误响应泄漏密码。
func invalidConfig() error { return fault(domain.Invalid, "Validation failed") }

// normalizeConfig 校验 value 的完整输入并剔除未知字段；Schema 数字/枚举/数组/必填约束和特定 Zod 转换在 Go 执行。
func (s *ServerInfo) normalizeConfig(value map[string]any) (map[string]any, error) {
	normalized, e := s.validateConfigNode(s.data.Schema, value, "")
	if e != nil {
		return nil, e
	}
	result, ok := normalized.(map[string]any)
	if !ok {
		return nil, invalidConfig()
	}
	return result, nil
}

// validateConfigNode 按 node 验证 value，path 只标识源配置路径；返回新对象或固定 DTO 错误。
func (s *ServerInfo) validateConfigNode(node *configSchema, value any, path string) (any, error) {
	if node == nil {
		return value, nil
	}
	if node.Ref != "" {
		return s.validateConfigNode(s.data.Schema.Defs[strings.TrimPrefix(node.Ref, "#/$defs/")], value, path)
	}
	if len(node.AnyOf) > 0 {
		for _, branch := range node.AnyOf {
			if result, e := s.validateConfigNode(branch, value, path); e == nil {
				return result, nil
			}
		}
		return nil, invalidConfig()
	}
	typeName, _ := node.Type.(string)
	if types, ok := node.Type.([]any); ok {
		for _, t := range types {
			copy := *node
			copy.Type = t
			if result, e := s.validateConfigNode(&copy, value, path); e == nil {
				return result, nil
			}
		}
		return nil, invalidConfig()
	}
	switch typeName {
	case "object":
		input, ok := value.(map[string]any)
		if !ok {
			return nil, invalidConfig()
		}
		result := map[string]any{}
		for key, child := range node.Properties {
			item, exists := input[key]
			if !exists {
				if len(child.Default) > 0 {
					if e := json.Unmarshal(child.Default, &item); e != nil {
						return nil, e
					}
					exists = true
				} else {
					for _, required := range node.Required {
						if required == key {
							return nil, invalidConfig()
						}
					}
					continue
				}
			}
			childPath := key
			if path != "" {
				childPath = path + "." + key
			}
			var e error
			result[key], e = s.validateConfigNode(child, item, childPath)
			if e != nil {
				return nil, e
			}
		}
		return result, nil
	case "array":
		input, ok := value.([]any)
		if !ok || node.MinItems != nil && len(input) < *node.MinItems {
			return nil, invalidConfig()
		}
		result := make([]any, len(input))
		for i, item := range input {
			var e error
			result[i], e = s.validateConfigNode(node.Items, item, path+"[]")
			if e != nil {
				return nil, e
			}
		}
		return result, nil
	case "null":
		if value != nil {
			return nil, invalidConfig()
		}
	case "boolean":
		strict := strings.HasPrefix(path, "integrityChecks.") && strings.HasSuffix(path, ".enabled") || path == "machineLearning.clip.enabled" || path == "machineLearning.facialRecognition.enabled" || path == "machineLearning.duplicateDetection.enabled" || path == "machineLearning.ocr.enabled"
		if !strict {
			if value == "true" {
				value = true
			}
			if value == "false" {
				value = false
			}
		}
		if _, ok := value.(bool); !ok {
			return nil, invalidConfig()
		}
	case "number", "integer":
		coerce := path == "ffmpeg.crf" || path == "ffmpeg.threads" || path == "ffmpeg.bframes" || path == "ffmpeg.refs" || path == "ffmpeg.gopSize"
		if coerce {
			switch v := value.(type) {
			case nil:
				value = float64(0)
			case bool:
				if v {
					value = float64(1)
				} else {
					value = float64(0)
				}
			case string:
				if strings.TrimSpace(v) == "" {
					value = float64(0)
				} else {
					n, e := strconv.ParseFloat(strings.TrimSpace(v), 64)
					if e != nil {
						return nil, invalidConfig()
					}
					value = n
				}
			}
		}
		n, ok := value.(float64)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) || typeName == "integer" && math.Trunc(n) != n || node.Minimum != nil && n < *node.Minimum || node.Maximum != nil && n > *node.Maximum {
			return nil, invalidConfig()
		}
	case "string":
		text, ok := value.(string)
		if !ok {
			return nil, invalidConfig()
		}
		if node.Pattern != "" {
			pattern, e := regexp.Compile(node.Pattern)
			if e != nil || !pattern.MatchString(text) {
				return nil, invalidConfig()
			}
		}
		if node.Format == "uri" && !configURL(text) {
			return nil, invalidConfig()
		}
		if strings.HasSuffix(path, ".cronExpression") && !gronx.New().IsValid(text) {
			return nil, invalidConfig()
		}
		if path == "server.externalDomain" || path == "oauth.accountManagementUrl" || path == "oauth.endSessionEndpoint" {
			if text != "" && !configURL(text) {
				return nil, invalidConfig()
			}
		}
		if path == "passkey.domain" || path == "passkey.additionalDomains[]" {
			u, e := url.Parse(text)
			if e != nil || u.Scheme != "https" || !strings.Contains(u.Hostname(), ".") || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
				return nil, invalidConfig()
			}

			value = text
		}
	}
	if len(node.Enum) > 0 {
		found := false
		for _, item := range node.Enum {
			if reflect.DeepEqual(item, value) {
				found = true
			}
		}
		if !found {
			return nil, invalidConfig()
		}
	}
	return value, nil
}

// configURL 仅接受有 scheme 且符合 URL 结构的 text，协议可为应用自定义 URI；特殊域约束由调用点验证。
func configURL(text string) bool {
	u, e := url.Parse(text)
	return e == nil && u.Scheme != "" && (u.Host != "" || u.Opaque != "")
}
