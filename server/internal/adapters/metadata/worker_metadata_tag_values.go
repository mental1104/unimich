package metadata

import (
	"encoding/base64"
	"regexp"
	"strconv"
	"strings"
)

var workerMetadataBinaryTag = regexp.MustCompile(`(?i)Binary(?: data)? (\d{1,10}) bytes`)

// workerMetadataTagValue 解开原UTF-8信封并沿ReadTask递归去掉nullish文字；数组保留空槽，不把它移动为不同Region索引。
// 返回修复值、原无效字节树、是否保留；字节以索引对象表示原Uint8Array的JSON形状。
func workerMetadataTagValue(value any) (any, any, bool) {
	switch v := value.(type) {
	case nil:
		return nil, nil, false
	case string:
		trimmed := workerMetadataTrim(v)
		if trimmed == "undef" || trimmed == "null" || trimmed == "undefined" {
			return nil, nil, false
		}
		if match := workerMetadataBinaryTag.FindStringSubmatch(v); match != nil {
			size, _ := strconv.ParseInt(match[1], 10, 64)
			return map[string]any{"_ctor": "BinaryField", "bytes": size, "rawValue": v}, nil, true
		}
		return v, nil, true
	case []any:
		out := make([]any, len(v))
		bytes := map[string]any{}
		for i, item := range v {
			fixed, raw, keep := workerMetadataTagValue(item)
			if keep {
				out[i] = fixed
			}
			if raw != nil {
				bytes[strconv.Itoa(i)] = raw
			}
		}
		if len(bytes) == 0 {
			return out, nil, true
		}
		return out, bytes, true
	case map[string]any:
		if len(v) == 1 {
			if payload, ok := v["__etvInvalidUtf8V1"].(map[string]any); ok && len(payload) == 2 {
				replacement, ok1 := payload["replacement"].(string)
				encoded, ok2 := payload["rawBase64"].(string)
				if ok1 && ok2 && strings.HasPrefix(replacement, "s:") && strings.HasPrefix(encoded, "b64:") {
					decoded, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, "b64:"))
					if e == nil {
						bytes := map[string]any{}
						for i, b := range decoded {
							bytes[strconv.Itoa(i)] = int(b)
						}
						fixed, _, keep := workerMetadataTagValue(strings.TrimPrefix(replacement, "s:"))
						return fixed, bytes, keep
					}
				}
			}
		}
		out := map[string]any{}
		bytes := map[string]any{}
		for key, item := range v {
			fixed, raw, keep := workerMetadataTagValue(item)
			if keep {
				out[key] = fixed
				if raw != nil {
					bytes[key] = raw
				}
			}
		}
		if len(bytes) == 0 {
			return out, nil, true
		}
		return out, bytes, true
	default:
		return value, nil, true
	}
}

// workerMetadataTrim 沿JS trim精确空白集合，包含BOM而不包括NEL，防止已有日期或nullish文字被不同识别。
func workerMetadataTrim(value string) string {
	return strings.Trim(value, " \t\n\v\f\r\u00a0\ufeff\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000")
}
