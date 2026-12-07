package email

import (
	"context"
	"embed"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"regexp"
	"strings"
	"unicode/utf16"
)

// layoutAssets 保留冻结 React 布局生成的展示资源和来源哈希；只有数据与插槽，无可执行 JS。
//
//go:embed assets/*.html assets/*.txt
var layoutAssets embed.FS

// Templates 使用内嵌布局和原变量替换/预览规则在 Go 内完成渲染。
type Templates struct{}

// templateTag 与原非跨行懒惰匹配相同；变量值只替换一遍，未知或空值保留原占位符。
var templateTag = regexp.MustCompile(`\{(.*?)\}`)

// previewTag 对齐原 <[^>]*>，重复剥离直到不再变化，不进行 HTML 实体解码。
var previewTag = regexp.MustCompile(`<[^>]*>`)

// escapeHTML 将 value 按原 React 或 lodash 的五字符规则转义，react 决定单引号编码，不做 URL 编码。
func escapeHTML(value string, react bool) string {
	quote := "&#39;"
	if react {
		quote = "&#x27;"
	}
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", quote).Replace(value)
}

// templateValue 读取原对象的 own 值或 Object.prototype 字符串表示；保留既有占位符行为，不执行函数或模板代码。
func templateValue(variables map[string]string, key string) string {
	if value, own := variables[key]; own {
		return value
	}
	switch key {
	case "__proto__":
		return "[object Object]"
	case "constructor":
		return "function Object() { [native code] }"
	case "toString", "valueOf", "toLocaleString", "hasOwnProperty", "isPrototypeOf", "propertyIsEnumerable", "__defineGetter__", "__defineSetter__", "__lookupGetter__", "__lookupSetter__":
		return "function " + key + "() { [native code] }"
	default:
		return ""
	}
}

// replaceTags 将 raw 中原允许 variables 替换为值，escaped 控制正文与 preview 的原差异。
func replaceTags(raw string, variables map[string]string, escaped bool) string {
	return templateTag.ReplaceAllStringFunc(raw, func(tag string) string {
		key := tag[1 : len(tag)-1]
		value := templateValue(variables, key)
		if value == "" {
			return tag
		}
		if escaped {
			return escapeHTML(value, false)
		}
		return value
	})
}

// preview 将 text 按原递归去标签、UTF-16 200 单元截断及不可见填充规则转换为 React 插槽文本与 padding。
func preview(text string) (string, string) {
	for {
		next := previewTag.ReplaceAllString(text, "")
		if next == text {
			break
		}
		text = next
	}
	units := utf16.Encode([]rune(text))
	if len(units) > 200 {
		units = units[:200]
	}
	padding := ""
	if len(units) < 200 {
		padding = "<div>" + strings.Repeat("\u00a0\u200c\u200b\u200d\ufeff", 200-len(units)) + "</div>"
	}
	return escapeHTML(string(utf16.Decode(units)), true), padding
}

// Preview 在 ctx 下渲染 name 的固定预览数据和当前 baseURL/custom；未知 name 不调用其他模板。
func (t *Templates) Preview(ctx context.Context, name, baseURL, custom string) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	variables := map[string]string{"baseUrl": baseURL}
	switch name {
	case "welcome":
		variables["displayName"] = "John Doe"
		variables["username"] = "john@doe.com"
		variables["password"] = "thisIsAPassword123"
	case "album-update":
		variables["albumId"] = "1"
		variables["albumName"] = "Favorite Photos"
		variables["recipientName"] = "Jane Doe"
	case "album-invite":
		variables["albumId"] = "1"
		variables["albumName"] = "John Doe's Favorites"
		variables["recipientName"] = "Jane Doe"
		variables["senderName"] = "John Doe"
	default:
		return "", nil
	}
	suffix := "default"
	if custom != "" {
		suffix = "custom"
	}
	layout, e := layoutAssets.ReadFile("assets/" + name + "-" + suffix + ".html")
	if e != nil {
		return "", fmt.Errorf("email layout unavailable: %w", e)
	}
	body := replaceTags(custom, variables, true)
	pre, padding := preview(replaceTags(custom, variables, false))
	return strings.NewReplacer("{{BASE_URL}}", escapeHTML(baseURL, true), "{{CONTENT}}", body, "{{PREVIEW}}", pre, "{{PADDING}}", padding).Replace(string(layout)), nil
}

// mailTextSpace 对齐原 HTML-to-text 的文本空白折叠；邮件正文不启用自动换行。
var mailTextSpace = regexp.MustCompile(`[ \t\n\r\f\x{200b}]+`)

// Test 在 ctx 下渲染当前 baseURL/displayName 的原测试邮件，不读取配置中的 welcome/album 模板。
func (t *Templates) Test(ctx context.Context, baseURL, displayName string) (domain.RenderedEmail, error) {
	if e := ctx.Err(); e != nil {
		return domain.RenderedEmail{}, e
	}
	h, e := layoutAssets.ReadFile("assets/test-default.html")
	if e != nil {
		return domain.RenderedEmail{}, e
	}
	text, e := layoutAssets.ReadFile("assets/test-default.txt")
	if e != nil {
		return domain.RenderedEmail{}, e
	}
	html := strings.NewReplacer("{{BASE_URL}}", escapeHTML(baseURL, true), "{{DISPLAY_NAME}}", escapeHTML(displayName, true)).Replace(string(h))
	plain := strings.NewReplacer("{{BASE_URL}}", baseURL, "{{DISPLAY_NAME}}", mailTextSpace.ReplaceAllString(displayName, " ")).Replace(string(text))
	// 原 HTML-to-text 会合并名字与问候前缀相邻的空白，不能只折叠字段内部。
	lines := strings.SplitN(plain, "\n", 2)
	lines[0] = mailTextSpace.ReplaceAllString(lines[0], " ")
	plain = strings.Join(lines, "\n")
	return domain.RenderedEmail{HTML: html, Text: plain}, nil
}
