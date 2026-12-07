package domain

import (
	"strings"
	"unicode/utf16"
)

// OCRSearchTokens 按原 JS UTF-16 字符范围切分 OCR 输入 text，CJK 连续片段使用重叠二元词，返回空格连接结果。
func OCRSearchTokens(text string) string {
	chars := utf16.Encode([]rune(text))
	tokens := []string{}
	cjk := func(c uint16) bool {
		return c >= 0x4e00 && c <= 0x9fff || c >= 0xac00 && c <= 0xd7af || c >= 0x3040 && c <= 0x30ff || c >= 0x3400 && c <= 0x4dbf
	}
	for i := 0; i < len(chars); {
		if chars[i] <= 32 {
			i++
			continue
		}
		start := i
		if cjk(chars[i]) {
			for i < len(chars) && cjk(chars[i]) {
				i++
			}
			if i-start == 1 {
				tokens = append(tokens, string(utf16.Decode(chars[start:i])))
			} else {
				for k := start; k < i-1; k++ {
					tokens = append(tokens, string(utf16.Decode(chars[k:k+2])))
				}
			}
		} else {
			for i < len(chars) && chars[i] > 32 && !cjk(chars[i]) {
				i++
			}
			tokens = append(tokens, string(utf16.Decode(chars[start:i])))
		}
	}
	return strings.Join(tokens, " ")
}
