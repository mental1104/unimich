package futoconnections

import (
	"github.com/mental1104/immich/server/go-api/internal/adapters/httpfetch"
	"net/http"
)

// discoveryAcceptEncoding 为发现请求复用原fetch协商头，不附加安装身份。
func discoveryAcceptEncoding(request *http.Request) { httpfetch.AcceptEncoding(request) }

// discoveryResponseBytes 在调用方关闭Body前解码原fetch响应；不引入额外实体限额。
func discoveryResponseBytes(response *http.Response) ([]byte, error) {
	return httpfetch.ResponseBytes(response)
}
