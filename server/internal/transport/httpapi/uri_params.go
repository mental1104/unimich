package httpapi

import (
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

// expressURIParam 对一个已匹配的参数执行一次decodeURIComponent语义；加号不变，非法转义/UTF-8返回false。
// 不解码静态段来重新选择路由，不将解码后的斜杠或百分号再次解释为路径结构。
func expressURIParam(raw string) (string, bool) {
	value, err := url.PathUnescape(raw)
	return value, err == nil && utf8.ValidString(value)
}

// expressURIError 将原始参数raw编码为原400消息；调用方位于全局JSON响应边界内，保留其ETag/HEAD/压缩。
func expressURIError(w http.ResponseWriter, raw string) {
	writeJSON(w, http.StatusBadRequest, struct {
		Message string `json:"message"`
	}{"Failed to decode param '" + raw + "'"})
}

// expressRouteParameters 在业务鉴权前解码本请求chi参数；全部校验后才替换值，返回false表示已发送400且不得调用业务。
// 参数名、原URL及路由结构不变；调用方每次匹配只调用一次，不能重复解码合法的%25或%2F。
func expressRouteParameters(w http.ResponseWriter, r *http.Request) bool {
	ctx := chi.RouteContext(r.Context())
	values := make([]string, len(ctx.URLParams.Values))
	for index, raw := range ctx.URLParams.Values {
		value, ok := expressURIParam(raw)
		if !ok {
			expressURIError(w, raw)
			return false
		}
		values[index] = value
	}
	copy(ctx.URLParams.Values, values)
	return true
}

// expressUnknownURIError 对原Nest的404通配路由逐段解码，仅校验、不改原URL；返回true表示错误已经响应。
// 普通/维护模式的Nest前缀均先经过此层；Nest作用域之外不调用，校验成功后不决定最终JSON/HTML外观。
func expressUnknownURIError(w http.ResponseWriter, r *http.Request) bool {
	for _, raw := range strings.Split(r.URL.EscapedPath(), "/") {
		if _, ok := expressURIParam(raw); !ok {
			expressURIError(w, raw)
			return true
		}
	}
	return false
}
