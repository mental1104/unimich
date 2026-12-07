package futobackend

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"path"
	"regexp"
	"strings"
)

// supportPathStart 对应原绝对 POSIX/Windows 路径起点；捕获左边界后保留该字符。
var supportPathStart = regexp.MustCompile(`(^|[\s"'(\[=])(/|[A-Za-z]:\\)`)
var supportAbsolutePath = regexp.MustCompile(`^(?:/|[A-Za-z]:\\)`)

// supportRedactor 拥有单会话随机 HMAC key；同一路径稳定替换，无法跨会话关联。
type supportRedactor struct{ key []byte }

// placeholder 为 value 生成原 12 hex 摘要及最多 8 字符扩展名；不泄露目录、文件名或完整摘要。
func (r supportRedactor) placeholder(value string) string {
	h := hmac.New(sha256.New, r.key)
	_, _ = h.Write([]byte(value))
	ext := path.Ext(strings.TrimRight(value, "\"'/\\"))
	base := path.Base(strings.TrimRight(value, "\"'/\\"))
	if strings.HasPrefix(base, ".") && strings.Count(base, ".") == 1 {
		ext = ""
	}
	if len(ext) > 8 {
		ext = ""
	}
	return "<path:" + hex.EncodeToString(h.Sum(nil))[:12] + ext + ">"
}

// text 按原贪婪文本匹配替换路径；错误文本的最后一个冒号空格后缀保留。
func (r supportRedactor) text(value string) string {
	loc := supportPathStart.FindStringSubmatchIndex(value)
	if loc == nil {
		return value
	}
	start := loc[4]
	end := len(value)
	if i := strings.LastIndex(value[start:], ": "); i >= 0 {
		end = start + i
	}
	return value[:start] + r.placeholder(value[start:end]) + value[end:]
}

// value 递归处理原路径字段、数组和绝对路径字符串，未知属性保持结构；仅云副本调用。
func (r supportRedactor) value(value any, isPath bool) any {
	switch v := value.(type) {
	case string:
		if isPath || supportAbsolutePath.MatchString(v) {
			return r.placeholder(v)
		}
		return r.text(v)
	case []any:
		for i, item := range v {
			v[i] = r.value(item, isPath)
		}
		return v
	case map[string]any:
		for field, item := range v {
			switch field {
			case "item", "current_files", "path", "paths", "name", "target", "excludes":
				v[field] = r.value(item, true)
			default:
				v[field] = r.value(item, false)
			}
		}
		return v
	}
	return value
}

// line 将工具 JSON 递归脱敏并重新编码；非 JSON 或解析失败按原文本路径规则处理。
func (r supportRedactor) line(value string) string {
	if strings.HasPrefix(value, "{") || strings.HasPrefix(value, "[") {
		var item any
		if json.Unmarshal([]byte(value), &item) == nil {
			raw, e := domain.FutoJSON(r.value(item, false))
			if e == nil {
				return string(raw)
			}
		}
	}
	return r.text(value)
}
