package httpapi

import "net/http"

// developmentCORS 对齐原configureExpress仅开发环境启用的默认cors；environment不是development时不改变响应。
// 正文解析由外层先执行，OPTIONS在路由/静态文件之前结束；不添加原版未启用的凭据或缓存期限。
func developmentCORS(environment string, next http.Handler) http.Handler {
	if environment != "development" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method != "OPTIONS" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET,HEAD,PUT,PATCH,POST,DELETE")
		w.Header().Set("Vary", "Access-Control-Request-Headers")
		if headers := r.Header.Get("Access-Control-Request-Headers"); headers != "" {
			w.Header().Set("Access-Control-Allow-Headers", headers)
		}
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusNoContent)
	})
}
