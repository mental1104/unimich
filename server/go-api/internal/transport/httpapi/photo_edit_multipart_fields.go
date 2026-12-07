package httpapi

import (
	"encoding/json"
	"strings"
)

// photoEditFieldPath 保存原append-field路径中影响顶层DTO类型的投影；无效语法整体按字面字段名处理。
// DTO只接受三个顶层标量，因此无需分配潜在数十亿项稀疏数组或保留永远会被拒绝的嵌套值。
type photoEditFieldPath struct {
	name   string
	nested bool
	array  bool
	append bool
}

// photoEditHeaderText 按原Busboy默认latin1解释非扩展MIME参数的原始字节。
// RFC2231扩展参数的ASCII编码保留，随后由mime.ParseMediaType按其显式字符集解码，不对正文值做latin1转换。
func photoEditHeaderText(raw string) string {
	var text strings.Builder
	text.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		text.WriteRune(rune(raw[i]))
	}
	return text.String()
}

// photoEditFormName 复现原Multer 2.4对HTML表单名称/文件名的三个转义回转；不执行通用URL解码。
// 普通百分号和%2F等保持字面值，避免把显示名意外变成路径。
func photoEditFormName(value string) string {
	return strings.NewReplacer("%0A", "\n", "%0a", "\n", "%0D", "\r", "%0d", "\r", "%22", "\"").Replace(value)
}

// parsePhotoEditFieldPath 对key执行原append-field 1.0.0语法；只返回顶层类型信息，未知字段仍计入Multer字段数。
// []只能位于末尾；数字索引和普通键保留原数组/对象区分，不按直觉接受残缺或额外尾部文本。
func parsePhotoEditFieldPath(key string) photoEditFieldPath {
	literal := photoEditFieldPath{name: key}
	first := strings.IndexByte(key, '[')
	if first < 0 {
		return literal
	}
	if first == 0 {
		return literal
	}
	result := photoEditFieldPath{name: key[:first]}
	position := first
	for position < len(key) {
		if key[position] != '[' {
			return literal
		}
		close := strings.IndexByte(key[position+1:], ']')
		if close < 0 {
			return literal
		}
		close += position + 1
		part := key[position+1 : close]
		if part == "" {
			if close != len(key)-1 {
				return literal
			}
			if !result.nested {
				result.append = true
			}
			return result
		}
		if !result.nested {
			result.nested = true
			result.array = true
			for i := 0; i < len(part); i++ {
				if part[i] < '0' || part[i] > '9' {
					result.array = false
					break
				}
			}
		}
		position = close + 1
	}
	return result
}

// appendPhotoEditField 将当前Multipart字符串加入fields，保持原顶层scalar/array/object转换。
// 嵌套内容只投影为空容器，因为原Zod对这些顶层字段首先返回类型错误，不能让嵌套parentId被当成缺失字段。
func appendPhotoEditField(fields map[string]json.RawMessage, key, value string) {
	path := parsePhotoEditFieldPath(key)
	old, exists := fields[path.name]
	kind := queueJSONType(old)
	if path.nested {
		if !exists {
			if path.array {
				fields[path.name] = json.RawMessage(`[]`)
			} else {
				fields[path.name] = json.RawMessage(`{}`)
			}
		} else if kind != "array" || !path.array {
			fields[path.name] = json.RawMessage(`{}`)
		}
		return
	}
	encoded, _ := json.Marshal(value)
	if !exists {
		if path.append {
			fields[path.name] = append(append([]byte{'['}, encoded...), ']')
		} else {
			fields[path.name] = encoded
		}
		return
	}
	// 现有对象接收普通同名字段时，只在其空键下追加，顶层仍为对象；嵌套内容不会进入合法DTO。
	if kind == "object" {
		return
	}
	if kind == "array" {
		fields[path.name] = json.RawMessage(`[]`)
		return
	}
	fields[path.name] = append(append(append([]byte{'['}, old...), ','), append(encoded, ']')...)
}
