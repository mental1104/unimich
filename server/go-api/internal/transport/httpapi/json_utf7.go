// UTF-7行为参考iconv-lite 0.7.3；MIT版权及移植说明见runtime/notices/json-body-charset。
package httpapi

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

// jsonUTF7Base64 判断原解码器允许的移位字节；IMAP除标准表外也接受逗号，保留原宽松行为。
func jsonUTF7Base64(value byte, imap bool) bool {
	return value >= 'A' && value <= 'Z' || value >= 'a' && value <= 'z' || value >= '0' && value <= '9' || value == '+' || value == '/' || imap && value == ','
}

// jsonUTF7Units 解码一个完整Base64分段为UTF-16码元，保留原奇字节丢弃及每次decode的首BOM移除。
// 原Node Buffer接受缺失填充及末尾不完整量子；Go返回的完整前缀字节仍有效，不能把余位错误升级成500。
func jsonUTF7Units(part []byte, imap bool) []uint16 {
	text := string(part)
	if imap {
		text = strings.ReplaceAll(text, ",", "/")
	}
	decoded, _ := base64.RawStdEncoding.DecodeString(text)
	units := make([]uint16, 0, len(decoded)/2)
	for index := 0; index+1 < len(decoded); index += 2 {
		units = append(units, binary.BigEndian.Uint16(decoded[index:]))
	}
	if len(units) > 0 && units[0] == 0xfeff {
		units = units[1:]
	}
	return units
}

// jsonUTF7Text 解码完整UTF-7/IMAP实体data，返回UTF-8视图；不拥有或修改输入，未校验JSON语法。
// 移位标记+-或&-还原字面符号，非表字符隐式退出且保留，EOF按原8字符块和剩余段分别解码。
// 码元先收集后转换，避免跨移位段的合法代理对被拆坏；孤立码元完整JS语义仍另列未验收。
func jsonUTF7Text(data []byte, imap bool) []byte {
	marker := byte('+')
	if imap {
		marker = '&'
	}
	units := make([]uint16, 0, len(data))
	for index := 0; index < len(data); {
		if data[index] != marker {
			value := uint16(data[index])
			if value >= 0x80 {
				value = 0xfffd
			}
			units = append(units, value)
			index++
			continue
		}
		start := index + 1
		end := start
		for end < len(data) && jsonUTF7Base64(data[end], imap) {
			end++
		}
		if end == start && end < len(data) && data[end] == '-' {
			units = append(units, uint16(marker))
		} else if end == len(data) {
			// 原write先发布整8字符组，end另用一个UTF-16BE解码器处理余段，BOM范围也分别计算。
			boundary := start + (end-start)/8*8
			units = append(units, jsonUTF7Units(data[start:boundary], imap)...)
			units = append(units, jsonUTF7Units(data[boundary:end], imap)...)
		} else {
			units = append(units, jsonUTF7Units(data[start:end], imap)...)
		}
		index = end
		if index < len(data) && data[index] == '-' {
			index++
		}
	}
	if len(units) > 0 && units[0] == 0xfeff {
		units = units[1:]
	}
	return []byte(string(utf16.Decode(units)))
}
