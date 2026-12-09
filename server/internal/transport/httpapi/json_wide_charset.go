// UTF-16/32行为参考iconv-lite 0.7.3；MIT版权及移植说明见runtime/notices/json-body-charset。
package httpapi

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

// jsonCharsetName 规范化已经通过utf-前缀门禁的标签，保留原iconv别名规则及末尾四位年份后缀。
// 不在此放宽HTTP门禁；未知编码仍由调用方拒绝，不能将任意其他字符集当作UTF-8。
func jsonCharsetName(label string) string {
	if len(label) >= 5 && label[len(label)-5] == ':' {
		year := label[len(label)-4:]
		if strings.Trim(year, "0123456789") == "" {
			label = label[:len(label)-5]
		}
	}
	var result strings.Builder
	for _, char := range strings.ToLower(label) {
		if char >= 'a' && char <= 'z' || char >= '0' && char <= '9' {
			result.WriteRune(char)
		}
	}
	return result.String()
}

// jsonUTF16BigEndian 按原BOM及前100个完整码元的零字节启发式判断完整输入，计数平局保留原LE默认。
func jsonUTF16BigEndian(data []byte) bool {
	if len(data) >= 2 {
		if data[0] == 0xfe && data[1] == 0xff {
			return true
		}
		if data[0] == 0xff && data[1] == 0xfe {
			return false
		}
	}
	le, be := 0, 0
	for index := 0; index+1 < len(data) && index < 200; index += 2 {
		if data[index] == 0 && data[index+1] != 0 {
			be++
		}
		if data[index] != 0 && data[index+1] == 0 {
			le++
		}
	}
	return be > le
}

// jsonUTF32BigEndian 按原BOM及前100个完整码点的BMP/无效值评分判断完整输入；平局为LE。
func jsonUTF32BigEndian(data []byte) bool {
	if len(data) >= 4 {
		if data[0] == 0 && data[1] == 0 && data[2] == 0xfe && data[3] == 0xff {
			return true
		}
		if data[0] == 0xff && data[1] == 0xfe && data[2] == 0 && data[3] == 0 {
			return false
		}
	}
	le, be := 0, 0
	for index := 0; index+3 < len(data) && index < 400; index += 4 {
		part := data[index : index+4]
		if part[0] != 0 || part[1] > 0x10 {
			be--
		}
		if part[3] != 0 || part[2] > 0x10 {
			le--
		}
		if part[0] == 0 && part[1] == 0 && (part[2] != 0 || part[3] != 0) {
			be++
		}
		if (part[0] != 0 || part[1] != 0) && part[2] == 0 && part[3] == 0 {
			le++
		}
	}
	return be > le
}

// jsonWideText 解码固定/自动UTF-16或UTF-32标签name；data由实体限额保护，返回UTF-8视图，不拥有输入。
// 原UTF-16丢弃末尾单字节，UTF-32末尾1至3字节产生一个替换字符；只删除第一个BOM。
// 孤立代理项在UTF-8视图中仍替换，完整JS孤立UTF-16码元的诊断/值语义尚不由此函数保证。
func jsonWideText(data []byte, name string) []byte {
	wide32 := strings.HasPrefix(name, "utf32")
	bigEndian := strings.HasSuffix(name, "be")
	if name == "utf16" {
		bigEndian = jsonUTF16BigEndian(data)
	}
	if name == "utf32" {
		bigEndian = jsonUTF32BigEndian(data)
	}
	var order binary.ByteOrder = binary.LittleEndian
	if bigEndian {
		order = binary.BigEndian
	}
	units := make([]uint16, 0, len(data)/2+1)
	if !wide32 {
		for index := 0; index+1 < len(data); index += 2 {
			units = append(units, order.Uint16(data[index:]))
		}
	} else {
		for index := 0; index+3 < len(data); index += 4 {
			value := order.Uint32(data[index:])
			if value > 0x10ffff {
				value = 0xfffd
			}
			if value >= 0x10000 {
				value -= 0x10000
				units = append(units, uint16(0xd800|(value>>10)), uint16(0xdc00|(value&0x3ff)))
			} else {
				units = append(units, uint16(value))
			}
		}
		if len(data)%4 != 0 {
			units = append(units, 0xfffd)
		}
	}
	if len(units) > 0 && units[0] == 0xfeff {
		units = units[1:]
	}
	return []byte(string(utf16.Decode(units)))
}
