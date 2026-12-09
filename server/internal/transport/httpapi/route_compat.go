package httpapi

import (
	"net/http"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
)

// expressNotFoundJSON 判断原Nest前缀router及实际排除路径是否接管path的404；其余由Express最终HTML处理。
// path是尚未解码的URL路径；不把/apiary、编码斜杠或排除端点的子路径错误划入Nest作用域。
func expressNotFoundJSON(path string) bool {
	path = strings.ToLower(path)
	if path == "/api" || strings.HasPrefix(path, "/api/") {
		return true
	}
	switch strings.TrimSuffix(path, "/") {
	case "/.well-known/immich", "/.well-known/webauthn", "/custom.css", "/favicon.ico":
		return true
	}
	return false
}

// expressRouteShape 只保存已注册路由的拼写和参数位置；不保存或直接调用业务handler，鉴权仍由原chi链执行。
type expressRouteShape struct {
	method string
	parts  []string
}

// expressRouteNode 仅索引注册路径，静态段优先于参数段；参数名称交回chi绑定，不在兼容层构造Actor或调用handler。
type expressRouteNode struct {
	static    map[string]*expressRouteNode
	parameter *expressRouteNode
	endpoints map[string]expressRouteShape
}

// add 将shape插入只读匹配树，路由注册结束后只调用一次；参数段共用分支，最终原chi仍执行自己的约束。
func (n *expressRouteNode) add(shape expressRouteShape) {
	for _, part := range shape.parts {
		if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
			if n.parameter == nil {
				n.parameter = &expressRouteNode{}
			}
			n = n.parameter
		} else {
			if n.static == nil {
				n.static = map[string]*expressRouteNode{}
			}
			key := strings.ToLower(part)
			if n.static[key] == nil {
				n.static[key] = &expressRouteNode{}
			}
			n = n.static[key]
		}
	}
	if n.endpoints == nil {
		n.endpoints = map[string]expressRouteShape{}
	}
	n.endpoints[shape.method] = shape
}

// find 以parts/index匹配method，静态分支失败后才尝试参数分支；深度受注册树限制，不随恶意路径无限递归。
func (n *expressRouteNode) find(method string, parts []string, index int) (expressRouteShape, bool) {
	if index == len(parts) {
		value, ok := n.endpoints[method]
		if !ok && method == "HEAD" {
			value, ok = n.endpoints["GET"]
		}
		return value, ok
	}
	if child := n.static[strings.ToLower(parts[index])]; child != nil {
		if value, ok := child.find(method, parts, index+1); ok {
			return value, true
		}
	}
	if n.parameter != nil && parts[index] != "" {
		return n.parameter.find(method, parts, index+1)
	}
	return expressRouteShape{}, false
}

// canonical 返回path匹配原默认大小写/单尾斜杠规则时的chi路由路径，参数原字节不变。
// 不合并双斜杠、不解码字面URL转义；返回false表示该shape不适用，不能把不存在的路由改成可访问路由。
func (s expressRouteShape) canonical(method, path string) (string, bool) {
	if method != s.method && !(method == "HEAD" && s.method == "GET") {
		return "", false
	}
	if path != "/" {
		path = strings.TrimSuffix(path, "/")
	}
	parts := strings.Split(path, "/")
	if len(parts) != len(s.parts) {
		return "", false
	}
	result := append([]string(nil), parts...)
	for index, expected := range s.parts {
		if strings.HasPrefix(expected, "{") && strings.HasSuffix(expected, "}") {
			if parts[index] == "" {
				return "", false
			}
			continue
		}
		if !strings.EqualFold(parts[index], expected) {
			return "", false
		}
		result[index] = expected
	}
	return strings.Join(result, "/"), true
}

// expressRouteDefaults 在路由已注册后首次请求时冻结匹配树；参数原值保留，变体仅改RoutePath。
// 全局正文解析先执行，Web/静态入口在外层处理；不改r.URL/Method、不直接分派handler、不绕过任何权限中间件。
func expressRouteDefaults(next http.Handler) http.Handler {
	var once sync.Once
	root := &expressRouteNode{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := chi.RouteContext(r.Context())
		if ctx == nil {
			next.ServeHTTP(w, r)
			return
		}
		path := ctx.RoutePath
		if path == "" {
			path = r.URL.EscapedPath()
		}
		once.Do(func() {
			_ = chi.Walk(ctx.Routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
				root.add(expressRouteShape{method: method, parts: strings.Split(route, "/")})
				return nil
			})
		})
		lookup := path
		if lookup != "/" {
			lookup = strings.TrimSuffix(lookup, "/")
		}
		if shape, ok := root.find(r.Method, strings.Split(lookup, "/"), 0); ok {
			if canonical, matches := shape.canonical(r.Method, path); matches {
				ctx.RoutePath = canonical
			}
		}
		next.ServeHTTP(w, r)
	})
}
