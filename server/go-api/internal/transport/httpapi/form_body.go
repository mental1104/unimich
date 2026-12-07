package httpapi

import (
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// formHex 把ASCII十六进制字节转为值；第二返回值表示合法，不能把坏转义静默当成零。
func formHex(value byte) (byte, bool) {
	switch {
	case value >= '0' && value <= '9':
		return value - '0', true
	case value >= 'a' && value <= 'f':
		return value - 'a' + 10, true
	case value >= 'A' && value <= 'F':
		return value - 'A' + 10, true
	}
	return 0, false
}

// formComponent 保留原qs的加号和百分号解码；UTF-8任一坏转义使整个组件回退，Latin1逐个合法转义解码。
func formComponent(value, charset string) string {
	value = strings.ReplaceAll(value, "+", " ")
	if charset != "iso-8859-1" {
		decoded, err := url.PathUnescape(value)
		if err != nil || !utf8.ValidString(decoded) {
			return value
		}
		return decoded
	}
	var out strings.Builder
	for index := 0; index < len(value); {
		if value[index] == '%' && index+2 < len(value) {
			high, a := formHex(value[index+1])
			low, b := formHex(value[index+2])
			if a && b {
				out.WriteRune(rune(high*16 + low))
				index += 3
				continue
			}
		}
		char, size := utf8.DecodeRuneInString(value[index:])
		out.WriteRune(char)
		index += size
	}
	return out.String()
}

// formBodyJSON 按原urlencoded默认depth=0解析已解码text；保留方括号字面键、重复值数组及1000参数限制。
// 返回供DTO使用的JSON和PostForm视图；忽略空键/__proto__，不构造原型或嵌套对象，不读取URL查询参数。
func formBodyJSON(text, charset string) (json.RawMessage, url.Values, error) {
	groups := url.Values{}
	order := []string{}
	if text != "" {
		if strings.Count(text, "&") >= 1000 {
			return nil, nil, errors.New("form parameter limit exceeded")
		}
		for _, part := range strings.Split(text, "&") {
			key, value := part, ""
			// qs优先在]=处分隔，允许方括号字面键中出现等号。
			index := strings.Index(part, "]=")
			if index >= 0 {
				index++
			} else {
				index = strings.IndexByte(part, '=')
			}
			if index >= 0 {
				key, value = part[:index], part[index+1:]
			}
			key, value = formComponent(key, charset), formComponent(value, charset)
			if key == "" {
				continue
			}
			if _, exists := groups[key]; !exists {
				order = append(order, key)
			}
			groups[key] = append(groups[key], value)
		}
	}
	values := url.Values{}
	// 原qs先把字段放进JS对象；整数属性按数值先枚举，随后才处理其余字段的首次出现顺序。
	indexKey := func(key string) (uint64, bool) {
		number, err := strconv.ParseUint(key, 10, 32)
		return number, err == nil && number < 4294967295 && strconv.FormatUint(number, 10) == key
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, first := indexKey(order[i])
		b, second := indexKey(order[j])
		if first != second {
			return first
		}
		return first && a < b
	})
	for _, key := range order {
		entries := groups[key]
		if key == "[]" {
			for index, value := range entries {
				field := strconv.Itoa(index)
				values[field] = append(values[field], value)
			}
			continue
		}
		if strings.HasPrefix(key, "[") && strings.HasSuffix(key, "]") {
			key = key[1 : len(key)-1]
		}
		if key == "__proto__" {
			continue
		}
		values[key] = append(values[key], entries...)
	}
	object := map[string]any{}
	for key, entries := range values {
		if len(entries) == 1 {
			object[key] = entries[0]
		} else {
			object[key] = entries
		}
	}
	raw, err := domain.FutoJSON(object)
	return raw, values, err
}

// formBodyText 只接受原UTF-8/ISO-8859-1两种正文字符集；百分号转义留给formComponent处理。
func formBodyText(data []byte, charset string) (string, error) {
	if charset == "" || charset == "utf-8" {
		decoded, err := jsonBodyText(data, "utf-8")
		return string(decoded), err
	}
	if charset != "iso-8859-1" {
		return "", errors.New("unsupported form charset")
	}
	var out strings.Builder
	for _, char := range data {
		out.WriteRune(rune(char))
	}
	return out.String(), nil
}
