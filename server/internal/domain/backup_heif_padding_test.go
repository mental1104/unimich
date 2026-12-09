package domain

import "testing"

// TestHEIFHandlerPadding 用纯合成 handler 验证名称零填充与未知尾部边界，不包含真实照片或 EXIF。
func TestHEIFHandlerPadding(t *testing.T) {
	for _, sample := range []struct {
		name     string
		suffix   []byte
		accepted bool
	}{
		{"terminated", []byte("synthetic\x00"), true},
		{"zero-padding", []byte("synthetic\x00\x00\x00"), true},
		{"unknown-trailer", []byte("synthetic\x00\x00x"), false},
		{"missing-terminator", []byte("synthetic"), false},
	} {
		// 每例独立构造 full-box 头、pict 类型和保留字段，避免复用被解析器修改的游标。
		t.Run(sample.name, func(t *testing.T) {
			data := make([]byte, 24)
			copy(data[8:12], "pict")
			data = append(data, sample.suffix...)
			if acceptedHEIFHandler(data) != sample.accepted {
				t.Fatal("Unexpected handler padding acceptance")
			}
		})
	}
}

// acceptedHEIFHandler 将只读 data 中 handler 的严格短路转为布尔结果，仅用于测试边界断言。
func acceptedHEIFHandler(data []byte) (accepted bool) {
	defer func() {
		if failure := recover(); failure != nil {
			if _, ok := failure.(backupHEIFInvalid); !ok {
				panic(failure)
			}
			accepted = false
		}
	}()
	parser := heifParser{data: data}
	parser.handler(heifBox{kind: "hdlr", data: 0, end: len(data)})
	return true
}
