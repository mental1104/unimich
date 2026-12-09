// Package jsonsyntax 提供冻结V8 JSON语法诊断，不执行JavaScript或TypeScript。
package jsonsyntax

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf16"
)

// jsonSyntaxScan 只校验JSON语法并定位原V8诊断，不构造业务值；使用显式容器栈避免深层输入耗尽Go调用栈。
type jsonSyntaxScan struct {
	text []uint16
	pos  int
}

// quoteJSONUnits 将JS UTF-16消息编码为JSON字符串，保留非配对代理项的转义，不能用替换字符改变错误正文。
func quoteJSONUnits(units []uint16) json.RawMessage {
	var out strings.Builder
	out.WriteByte('"')
	for i := 0; i < len(units); i++ {
		c := units[i]
		switch c {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteByte(byte(c))
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if c < 32 {
				fmt.Fprintf(&out, `\u%04x`, c)
			} else if c >= 0xd800 && c <= 0xdbff && i+1 < len(units) && units[i+1] >= 0xdc00 && units[i+1] <= 0xdfff {
				out.WriteRune(utf16.DecodeRune(rune(c), rune(units[i+1])))
				i++
			} else if c >= 0xd800 && c <= 0xdfff {
				fmt.Fprintf(&out, `\u%04x`, c)
			} else {
				out.WriteRune(rune(c))
			}
		}
	}
	out.WriteByte('"')
	return json.RawMessage(out.String())
}

// jsonSyntaxWords 把固定诊断和位置等Go文本转为JS代码单元；输入不含来自请求的非配对代理项。
func jsonSyntaxWords(value string) []uint16 { return utf16.Encode([]rune(value)) }

// whitespace 只跳过JSON四种合法空白，不能把Unicode空格或BOM当JSON语法空白。
func (s *jsonSyntaxScan) whitespace() {
	for s.pos < len(s.text) {
		switch s.text[s.pos] {
		case ' ', '\t', '\r', '\n':
			s.pos++
		default:
			return
		}
	}
}

// position 为当前UTF-16位置生成原V8行列诊断，行列从1开始，位置从0开始。
func (s *jsonSyntaxScan) position(message string) []uint16 {
	line, column := 1, 1
	for _, c := range s.text[:s.pos] {
		if c == '\n' {
			line++
			column = 1
		} else {
			column++
		}
	}
	if !strings.HasSuffix(message, "JSON") {
		message += " in JSON"
	}
	return jsonSyntaxWords(fmt.Sprintf("%s at position %d (line %d column %d)", message, s.pos, line, column))
}

// unexpected 保留原短输入全文、长输入当前位置前后10代码单元的预览及单代码单元token。
func (s *jsonSyntaxScan) unexpected() []uint16 {
	if s.pos == len(s.text) {
		return jsonSyntaxWords("Unexpected end of JSON input")
	}
	message := append(jsonSyntaxWords("Unexpected token '"), s.text[s.pos])
	message = append(message, jsonSyntaxWords("', ")...)
	start, end := 0, len(s.text)
	if len(s.text) > 20 {
		start = max(0, s.pos-10)
		end = min(len(s.text), s.pos+10)
	}
	if start > 0 {
		message = append(message, '.', '.', '.')
	}
	message = append(message, '"')
	message = append(message, s.text[start:end]...)
	message = append(message, '"')
	if end < len(s.text) {
		message = append(message, '.', '.', '.')
	}
	return append(message, jsonSyntaxWords(" is not valid JSON")...)
}

// stringValue 消费带引号字符串，校验控制字符与转义；返回nil表示成功，错误位置不越过真正非法代码单元。
func (s *jsonSyntaxScan) stringValue() []uint16 {
	s.pos++
	for s.pos < len(s.text) {
		c := s.text[s.pos]
		s.pos++
		if c == '"' {
			return nil
		}
		if c < 32 {
			s.pos--
			return s.position("Bad control character in string literal")
		}
		if c != '\\' {
			continue
		}
		if s.pos == len(s.text) {
			return s.unexpected()
		}
		c = s.text[s.pos]
		switch c {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			s.pos++
		case 'u':
			s.pos++
			for i := 0; i < 4; i++ {
				if s.pos == len(s.text) {
					return s.position("Bad Unicode escape")
				}
				c = s.text[s.pos]
				if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
					return s.position("Bad Unicode escape")
				}
				s.pos++
			}
		default:
			return s.position("Bad escaped character")
		}
	}
	return s.position("Unterminated string")
}

// numberValue 消费JSON数值，保留负号、小数和指数缺失的原分支；尾部多余字符交容器或根判断。
func (s *jsonSyntaxScan) numberValue() []uint16 {
	if s.text[s.pos] == '-' {
		s.pos++
		if s.pos == len(s.text) || s.text[s.pos] < '0' || s.text[s.pos] > '9' {
			return s.position("No number after minus sign")
		}
	}
	if s.text[s.pos] == '0' {
		s.pos++
		if s.pos < len(s.text) && s.text[s.pos] >= '0' && s.text[s.pos] <= '9' {
			return s.position("Unexpected number")
		}
	} else {
		for s.pos < len(s.text) && s.text[s.pos] >= '0' && s.text[s.pos] <= '9' {
			s.pos++
		}
	}
	if s.pos < len(s.text) && s.text[s.pos] == '.' {
		s.pos++
		if s.pos == len(s.text) || s.text[s.pos] < '0' || s.text[s.pos] > '9' {
			return s.position("Unterminated fractional number")
		}
		for s.pos < len(s.text) && s.text[s.pos] >= '0' && s.text[s.pos] <= '9' {
			s.pos++
		}
	}
	if s.pos < len(s.text) && (s.text[s.pos] == 'e' || s.text[s.pos] == 'E') {
		s.pos++
		if s.pos < len(s.text) && (s.text[s.pos] == '+' || s.text[s.pos] == '-') {
			s.pos++
		}
		if s.pos == len(s.text) || s.text[s.pos] < '0' || s.text[s.pos] > '9' {
			return s.position("Exponent part is missing a number")
		}
		for s.pos < len(s.text) && s.text[s.pos] >= '0' && s.text[s.pos] <= '9' {
			s.pos++
		}
	}
	return nil
}

// value 消费一个值或把新容器压入stack；stack状态保存父容器下一步，返回nil只表示当前token合法。
func (s *jsonSyntaxScan) value(stack *[]byte) []uint16 {
	if s.pos == len(s.text) {
		return s.unexpected()
	}
	switch c := s.text[s.pos]; {
	case c == '{':
		s.pos++
		*stack = append(*stack, 'k')
	case c == '[':
		s.pos++
		*stack = append(*stack, 'a')
	case c == '"':
		return s.stringValue()
	case c == '-' || c >= '0' && c <= '9':
		return s.numberValue()
	case c == 't' || c == 'f' || c == 'n':
		word := "null"
		if c == 't' {
			word = "true"
		}
		if c == 'f' {
			word = "false"
		}
		for _, unit := range word {
			if s.pos == len(s.text) || s.text[s.pos] != uint16(unit) {
				return s.unexpected()
			}
			s.pos++
		}
	default:
		return s.unexpected()
	}
	return nil
}

// BodyMessage 返回原严格body-parser消息；data为已解码UTF8正文，nil表示语法合法或原空正文特例。
func BodyMessage(data []byte) json.RawMessage { return message(data, true) }

// ParseMessage 返回原JSON.parse诊断；data是JSON文本，支持primitive，空文本视为语法错误，不执行脚本。
func ParseMessage(data []byte) json.RawMessage {
	// V8仅对完整的这三个文本使用简写诊断；加空白时仍由普通token路径处理。
	switch string(data) {
	case "undefined", "NaN", "Infinity":
		return quoteJSONUnits(jsonSyntaxWords(`"` + string(data) + `" is not valid JSON`))
	}
	return message(data, false)
}

// message 在strict下应用原body-parser顶层限制；否则只校验JSON.parse语法，返回已编码诊断或nil。
func message(data []byte, strict bool) json.RawMessage {
	if strict && len(data) == 0 {
		return nil
	}
	s := jsonSyntaxScan{text: utf16.Encode([]rune(string(data)))}
	s.whitespace()
	if strict && (s.pos == len(s.text) || s.text[s.pos] != '{' && s.text[s.pos] != '[') {
		return quoteJSONUnits(s.unexpected())
	}
	if json.Valid(data) {
		return nil
	}
	stack := []byte{}
	message := s.value(&stack)
	for message == nil {
		s.whitespace()
		if len(stack) == 0 {
			if s.pos != len(s.text) {
				message = s.position("Unexpected non-whitespace character after JSON")
			}
			break
		}
		i := len(stack) - 1
		state := stack[i]
		var c uint16
		if s.pos < len(s.text) {
			c = s.text[s.pos]
		}
		switch state {
		case 'k', 'K':
			if c == '}' && state == 'k' {
				s.pos++
				stack = stack[:i]
				continue
			}
			if c != '"' {
				if state == 'k' {
					message = s.position("Expected property name or '}'")
				} else {
					message = s.position("Expected double-quoted property name")
				}
				continue
			}
			message = s.stringValue()
			stack[i] = 'c'
		case 'c':
			if c != ':' {
				message = s.position("Expected ':' after property name")
			} else {
				s.pos++
				stack[i] = 'v'
			}
		case 'v':
			stack[i] = 'o'
			message = s.value(&stack)
		case 'o':
			if c == '}' {
				s.pos++
				stack = stack[:i]
			} else if c == ',' {
				s.pos++
				stack[i] = 'K'
			} else {
				message = s.position("Expected ',' or '}' after property value")
			}
		case 'a', 'V':
			if c == ']' && state == 'a' {
				s.pos++
				stack = stack[:i]
			} else {
				stack[i] = 'l'
				message = s.value(&stack)
			}
		case 'l':
			if c == ']' {
				s.pos++
				stack = stack[:i]
			} else if c == ',' {
				s.pos++
				stack[i] = 'V'
			} else {
				message = s.position("Expected ',' or ']' after array element")
			}
		}
	}
	if message == nil {
		return nil
	}
	return quoteJSONUnits(message)
}
