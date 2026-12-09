package email

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"golang.org/x/net/html"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// workerNotificationLayouts 是冻结原 React renderer 生成的纯展示资源；保留默认/自定义与密码/CID结构分支。
//
//go:embed worker_notification_assets/*.html worker_notification_assets/*.txt
var workerNotificationLayouts embed.FS

// workerNotificationSlot 只匹配原静态资源中的固定变量槽位，单次替换避免用户内容被再次当作槽位。
var workerNotificationSlot = regexp.MustCompile(`UNIMICH_(?:BASE_URL|DISPLAY_NAME|USERNAME|PASSWORD|ALBUM_ID|ALBUM_NAME|SENDER_NAME|RECIPIENT_NAME|CID)_SLOT`)

// workerNotificationLines 折叠 HTML-to-text 的行内空白，不合并段落间换行。
var workerNotificationLines = regexp.MustCompile(`[ \t\f\x{200b}]+`)

// workerNotificationOrderedLine 保留有序列表的原单空格缩进，不在每一行重新编译表达式。
var workerNotificationOrderedLine = regexp.MustCompile(`^ [0-9]+\. `)

// workerNotificationPlain 将 raw 自定义 HTML 转为邮件纯文本；跳过脚本样式，保留段落/换行/列表/链接语义。
func workerNotificationPlain(raw string) (string, error) {
	root, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return "", err
	}
	var body strings.Builder
	// write 递归处理当前节点，只有自定义正文进入本转换，外部固定布局仍使用冻结原纯文本。
	var write func(*html.Node)
	write = func(node *html.Node) {
		if node.Type == html.TextNode {
			body.WriteString(mailTextSpace.ReplaceAllString(node.Data, " "))
			return
		}
		if node.Type != html.ElementNode {
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				write(child)
			}
			return
		}
		tag := node.Data
		if tag == "head" || tag == "script" || tag == "style" || tag == "img" {
			return
		}
		if tag == "br" {
			body.WriteByte('\n')
			return
		}
		block := tag == "p" || tag == "div" || tag == "section" || tag == "table" || tag == "tr" || tag == "ul" || tag == "ol"
		heading := len(tag) == 2 && tag[0] == 'h' && tag[1] >= '1' && tag[1] <= '6'
		if block || heading {
			body.WriteString("\n\n")
		}
		if tag == "li" {
			if node.Parent != nil && node.Parent.Data == "ol" {
				index := 1
				for sibling := node.PrevSibling; sibling != nil; sibling = sibling.PrevSibling {
					if sibling.Type == html.ElementNode && sibling.Data == "li" {
						index++
					}
				}
				body.WriteString("\n " + strconv.Itoa(index) + ". ")
			} else {
				body.WriteString("\n * ")
			}
		}
		start := body.Len()
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			write(child)
		}
		if tag == "a" {
			href := ""
			for _, attribute := range node.Attr {
				if attribute.Key == "href" {
					href = attribute.Val
				}
			}
			value := body.String()[start:]
			if href != "" && href != value && !strings.HasPrefix(href, "#") {
				body.WriteString(" " + href)
			}
		}
		if heading {
			current := body.String()
			body.Reset()
			body.WriteString(current[:start])
			body.WriteString(cases.Upper(language.Und).String(current[start:]))
		}
		if block || heading {
			body.WriteString("\n\n")
		}
	}
	write(root)
	text := body.String()
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		normalized := workerNotificationLines.ReplaceAllString(line, " ")
		if strings.HasPrefix(normalized, " * ") || workerNotificationOrderedLine.MatchString(normalized) {
			lines[i] = strings.TrimRight(normalized, " ")
		} else {
			lines[i] = strings.TrimSpace(normalized)
		}
	}
	text = strings.Join(lines, "\n")
	for strings.Contains(text, "\n\n\n") {
		text = strings.ReplaceAll(text, "\n\n\n", "\n\n")
	}
	return strings.Trim(text, "\n"), nil
}

// RenderWorkerNotification 在 ctx 下将 template/custom/variables 渲染为原 HTML 与纯文本，不执行 JS 或使用网络字体。
// variables 只含业务公开字段；密码仅保留在这次结果和原 SendMail 持久化负载，渲染器不记录日志。
func (t *Templates) RenderWorkerNotification(ctx context.Context, template, custom string, variables map[string]string) (domain.RenderedEmail, error) {
	if err := ctx.Err(); err != nil {
		return domain.RenderedEmail{}, err
	}
	if template != "welcome" && template != "album-invite" && template != "album-update" {
		return domain.RenderedEmail{}, errors.New("unsupported worker notification template")
	}
	variant := "without"
	if template == "welcome" && variables["password"] != "" || template != "welcome" && variables["cid"] != "" {
		variant = "with"
	}
	mode := "default"
	if custom != "" {
		mode = "custom"
	}
	prefix := "worker_notification_assets/" + template + "-" + mode + "-" + variant
	rawHTML, err := workerNotificationLayouts.ReadFile(prefix + ".html")
	if err != nil {
		return domain.RenderedEmail{}, err
	}
	rawText, err := workerNotificationLayouts.ReadFile(prefix + ".txt")
	if err != nil {
		return domain.RenderedEmail{}, err
	}
	h, plain := string(rawHTML), string(rawText)
	if custom != "" {
		escaped := replaceTags(custom, variables, true)
		pre, padding := preview(replaceTags(custom, variables, false))
		h = strings.Replace(h, "<title>UNIMICH_CONTENT_SLOT</title>", "<title>"+pre+"</title>", 1)
		start := strings.Index(h, `data-skip-in-text="true">UNIMICH_CONTENT_SLOT`)
		if start < 0 {
			return domain.RenderedEmail{}, errors.New("worker notification preview slot missing")
		}
		start += len(`data-skip-in-text="true">`)
		end := strings.Index(h[start:], "</div></div>")
		if end < 0 {
			return domain.RenderedEmail{}, errors.New("worker notification preview boundary missing")
		}
		h = h[:start] + pre + padding + h[start+end+len("</div>"):]
		h = strings.Replace(h, "UNIMICH_CONTENT_SLOT", escaped, 1)
		customPlain, err := workerNotificationPlain(escaped)
		if err != nil {
			return domain.RenderedEmail{}, err
		}
		plain = strings.Replace(plain, "UNIMICH_CONTENT_SLOT", customPlain, 1)
	}
	keys := map[string]string{"BASE_URL": "baseUrl", "DISPLAY_NAME": "displayName", "USERNAME": "username", "PASSWORD": "password", "ALBUM_ID": "albumId", "ALBUM_NAME": "albumName", "SENDER_NAME": "senderName", "RECIPIENT_NAME": "recipientName", "CID": "cid"}
	replace := func(input string, htmlMode bool) string {
		return workerNotificationSlot.ReplaceAllStringFunc(input, func(slot string) string {
			key := strings.TrimSuffix(strings.TrimPrefix(slot, "UNIMICH_"), "_SLOT")
			value := variables[keys[key]]
			if htmlMode {
				return escapeHTML(value, true)
			}
			return mailTextSpace.ReplaceAllString(value, " ")
		})
	}
	return domain.RenderedEmail{HTML: replace(h, true), Text: replace(plain, false)}, nil
}

// workerNotificationAttachmentPart 在 writer 下写入 attachment 的实际文件；按任意 filename 扩展名推断 MIME，未知类型回退 octet-stream。
// 文件错误传播，附件不从 URL 获取，也不要求持久化名称带 album-thumbnail 前缀。
func workerNotificationAttachmentPart(writer *multipart.Writer, attachment ports.WorkerNotificationAttachment) error {
	data, err := os.ReadFile(attachment.Path)
	if err != nil {
		return err
	}
	kind := mime.TypeByExtension(strings.ToLower(filepath.Ext(attachment.Filename)))
	if kind == "" {
		kind = "application/octet-stream"
	}
	header := textproto.MIMEHeader{"Content-Type": {mime.FormatMediaType(kind, map[string]string{"name": attachment.Filename})}, "Content-Transfer-Encoding": {"base64"}, "Content-Disposition": {mime.FormatMediaType("inline", map[string]string{"filename": attachment.Filename})}, "Content-ID": {"<" + attachment.CID + ">"}}
	part, err := writer.CreatePart(header)
	if err != nil {
		return err
	}
	encoded := base64.StdEncoding.EncodeToString(data)
	for len(encoded) > 76 {
		if _, err := io.WriteString(part, encoded[:76]+"\r\n"); err != nil {
			return err
		}
		encoded = encoded[76:]
	}
	_, err = io.WriteString(part, encoded)
	return err
}

// SendWorkerNotification 在 ctx 下复用原 SMTP TCP/TLS/认证；mail 的 inline 附件与 alternative 正文一并发送。
// 仅本次调用拥有连接，DATA 未被接受时向队列报错，不发送真实用户重试或自行增加尝试次数。
func (s *SMTP) SendWorkerNotification(ctx context.Context, policy ports.WorkerNotificationPolicy, mailData ports.WorkerNotificationMail) error {
	id, sender, recipient, alternative, err := messageMIME(domain.OutgoingEmail{From: policy.From, To: mailData.To, Subject: mailData.Subject, Content: domain.RenderedEmail{HTML: mailData.HTML, Text: mailData.Text}, Transport: policy.Transport})
	if err != nil {
		return err
	}
	session, err := dialSMTP(ctx, policy.Transport)
	if err != nil {
		return err
	}
	defer session.Close()
	if err := session.client.Mail(sender); err != nil {
		return err
	}
	if err := session.client.Rcpt(string(recipient)); err != nil {
		return err
	}
	writer, err := session.client.Data()
	if err != nil {
		return err
	}
	// 原附件在 SMTP DATA 已获准后读取；构建失败直接由会话关闭中断，不 Close writer 发送半封邮件。
	data := alternative
	if len(mailData.ImageAttachments) > 0 {
		parsed, err := mail.ReadMessage(bytes.NewReader(alternative))
		if err != nil {
			return err
		}
		content, err := io.ReadAll(parsed.Body)
		if err != nil {
			return err
		}
		var relatedBody bytes.Buffer
		related := multipart.NewWriter(&relatedBody)
		part, err := related.CreatePart(textproto.MIMEHeader{"Content-Type": {parsed.Header.Get("Content-Type")}})
		if err != nil {
			return err
		}
		if _, err := part.Write(content); err != nil {
			return err
		}
		for _, attachment := range mailData.ImageAttachments {
			if err := workerNotificationAttachmentPart(related, attachment); err != nil {
				return err
			}
		}
		if err := related.Close(); err != nil {
			return err
		}
		var message bytes.Buffer
		fmt.Fprintf(&message, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=%q\r\n\r\n", parsed.Header.Get("From"), parsed.Header.Get("To"), parsed.Header.Get("Subject"), id, time.Now().Format(time.RFC1123Z), related.Boundary())
		message.Write(relatedBody.Bytes())
		data = message.Bytes()
	}

	if _, err := writer.Write(data); err != nil {
		return err
	}
	return writer.Close()
}
