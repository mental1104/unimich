package oidc

import (
	"context"
	"encoding/base64"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/adapters/httpfetch"
	"net/http"
	"net/url"
	"strings"
)

// Picture 按原全局fetch读取raw声明的公开头像，ctx取消会中止下载；不使用提供方Bearer或client secret。
// 头像HTTP不受OIDC allowInsecureRequests限制；保留20次跳转及系统/额外CA验证，不关闭TLS校验。
func (p *Provider) Picture(ctx context.Context, raw string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	target, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if target.Scheme == "data" {
		return pictureData(target.Opaque)
	}
	// 原fetch在发送前拒绝URL内嵌凭据，不能由net/http替换为Basic Authorization。
	if target.User != nil {
		return nil, errors.New("picture URL credentials are not allowed")
	}
	transport, err := p.pictureTransport()
	if err != nil {
		return nil, err
	}
	defer transport.CloseIdleConnections()
	transport.DisableCompression = true
	client := &http.Client{Transport: transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 20 {
			return errors.New("too many picture redirects")
		}
		httpfetch.AcceptEncoding(r)
		return nil
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	httpfetch.AcceptEncoding(request)
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, errors.New("failed to fetch OAuth picture")
	}
	return httpfetch.ResponseBytes(response)
}

// pictureData 保留fetch允许的data图片URL；只解释首个逗号后的字节，格式/内容合法性仍由真实图像解码器判断。
// URL百分号解码不把加号改为空格；base64接受标准填充或省略填充及ASCII空白。
func pictureData(raw string) ([]byte, error) {
	header, payload, found := strings.Cut(raw, ",")
	if !found {
		return nil, errors.New("invalid picture data URL")
	}
	decoded, err := url.PathUnescape(payload)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(header)), ";base64") {
		return []byte(decoded), nil
	}
	decoded = strings.Map(func(c rune) rune {
		switch c {
		case '\t', '\n', '\f', '\r', ' ':
			return -1
		}
		return c
	}, decoded)
	if len(decoded)%4 == 0 {
		return base64.StdEncoding.DecodeString(decoded)
	}
	return base64.RawStdEncoding.DecodeString(decoded)
}
