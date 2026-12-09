package httpapi

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	textunicode "golang.org/x/text/encoding/unicode"
)

const jsonBodyLimit = 10 * 1024 * 1024

// bodyParsedKey 标记本请求已通过全局解析，Web外层和独立API路由可共用guard而不重复解压或限额。
type bodyParsedKey struct{}

// parsedBodyJSONKey 缓存已受实体字节上限约束的解析结果，避免UTF转码或表单JSON展开后再次施加错误的实体限额。
type parsedBodyJSONKey struct{}

// jsonBodyBytes 解压r的完整JSON实体，限额作用于解压后字节；不拥有原始请求Body。
// close只关闭自有解码器，返回读取/编码/限额错误；调用者仍须消费当前请求余下输入。
func jsonBodyBytes(r *http.Request) ([]byte, error) {
	var reader io.Reader = r.Body
	switch strings.ToLower(r.Header.Get("Content-Encoding")) {
	case "", "identity":
	case "gzip":
		stream, err := gzip.NewReader(r.Body)
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		reader = stream
	case "deflate":
		stream, err := zlib.NewReader(r.Body)
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		reader = stream
	case "br":
		reader = brotli.NewReader(r.Body)
	case "zstd":
		stream, err := zstd.NewReader(r.Body, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		reader = stream
	default:
		return nil, errors.New("unsupported body encoding")
	}
	data, err := io.ReadAll(io.LimitReader(reader, jsonBodyLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > jsonBodyLimit {
		return nil, errors.New("body limit exceeded")
	}
	return data, nil
}

// jsonBodyText 把原UTF编码解码为UTF-8并去除首个BOM；非法UTF-8按Unicode最大无效子序列替换。
// charset已通过外层utf-前缀约束，内部保留原标签别名；不支持的标签返回错误，孤立代理项/流式解码仍有未验收边界。
func jsonBodyText(data []byte, charset string) ([]byte, error) {
	name := jsonCharsetName(charset)
	if name == "" || name == "utf8" {
		data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
		if utf8.Valid(data) {
			return data, nil
		}
		// Node的StringDecoder会把截断的合法前缀整体替换；逐字节DecodeRune会改变诊断位置与预览。
		return textunicode.UTF8.NewDecoder().Bytes(data)
	}
	if name == "utf16" || name == "utf16le" || name == "utf16be" || name == "utf32" || name == "utf32le" || name == "utf32be" {
		return jsonWideText(data, name), nil
	}
	if name == "utf7" || name == "utf7imap" {
		return jsonUTF7Text(data, name == "utf7imap"), nil
	}
	return nil, errors.New("unsupported JSON charset")
}

// bodyParserReply 发送原解析阶段的紧凑JSON及强ETag；解析发生在压缩之前，不能添加Vary或业务缓存头。
// messageJSON为本模块生成的JSON字符串字面值，不能直接接收未经编码的请求文本。
func bodyParserReply(w http.ResponseWriter, r *http.Request, status int, messageJSON json.RawMessage) {
	body := append([]byte(`{"message":`), messageJSON...)
	body = append(body, '}')
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	panoramaTextHeaders(w, body)
	w.Header().Del("Vary")
	w.WriteHeader(status)
	if r.Method != "HEAD" {
		_, _ = w.Write(body)
	}
}

// jsonBodyGuard 保留原JSON/表单解析在静态文件、HTML、路由和鉴权之前的顺序；独立API也可安全复用。
// 解压后实体受原10MiB限制，DTO读取统一JSON视图；框架对非SyntaxError的原500不擅自改成413/415。
func jsonBodyGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(bodyParsedKey{}) != nil {
			next.ServeHTTP(w, r)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), bodyParsedKey{}, true))
		kind, parameters, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		form := kind == "application/x-www-form-urlencoded"
		if kind != "application/json" && !form || r.Body == nil || r.Body == http.NoBody && r.Header.Get("Content-Length") == "" && len(r.TransferEncoding) == 0 {
			next.ServeHTTP(w, r)
			return
		}
		data, err := jsonBodyBytes(r)
		if err == nil && form {
			var text string
			text, err = formBodyText(data, strings.ToLower(parameters["charset"]))
			if err == nil {
				data, r.PostForm, err = formBodyJSON(text, strings.ToLower(parameters["charset"]))
			}
		} else if err == nil {
			data, err = jsonBodyText(data, strings.ToLower(parameters["charset"]))
		}
		if err != nil {
			_, _ = io.Copy(io.Discard, r.Body)
			bodyParserReply(w, r, 500, json.RawMessage(`"Internal server error"`))
			return
		}
		if message := jsonBodySyntaxMessage(data); !form && message != nil {
			bodyParserReply(w, r, 400, message)
			return
		}
		if len(data) == 0 {
			data = []byte(`{}`)
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		r = r.WithContext(context.WithValue(r.Context(), parsedBodyJSONKey{}, data))
		next.ServeHTTP(w, r)
	})
}
