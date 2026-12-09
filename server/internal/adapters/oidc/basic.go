package oidc

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
)

// basicTransport 仅对真实 token 端点的 Basic 请求保留原 oauth4webapi 编码，不修改其他端点的鉴权。
type basicTransport struct {
	base                       http.RoundTripper
	endpoint, clientID, secret string
}

// RoundTrip 克隆 r 后设置原编码凭据；不会把 client secret 添加到 URL 或运行日志。
func (t basicTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.String() == t.endpoint && strings.HasPrefix(r.Header.Get("Authorization"), "Basic ") {
		copy := r.Clone(r.Context())
		credential := originalFormEncode(t.clientID) + ":" + originalFormEncode(t.secret)
		copy.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(credential)))
		return t.base.RoundTrip(copy)
	}
	return t.base.RoundTrip(r)
}

// originalFormEncode 按原算法编码 value 的 UTF-8 字节，只有 ASCII 字母数字不转义，空格使用加号。
func originalFormEncode(value string) string {
	var out strings.Builder
	for _, b := range []byte(value) {
		if b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' {
			out.WriteByte(b)
		} else if b == ' ' {
			out.WriteByte('+')
		} else {
			_, _ = fmt.Fprintf(&out, "%%%02X", b)
		}
	}
	return out.String()
}
