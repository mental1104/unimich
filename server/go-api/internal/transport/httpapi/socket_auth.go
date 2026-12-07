package httpapi

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// AuthenticateSocket 仅从握手 r 的 HTTP 头/Cookie 验证，忽略查询及 Socket.IO auth payload；ctx 随连接鉴权超时取消。
// 原 socket 路径默认要求 all scope 且拒绝分享身份；返回真实用户和会话用于房间，凭据不留在 socket 数据中。
func AuthenticateSocket(ctx context.Context, r *http.Request, identity *application.Identity) (domain.Actor, error) {
	request := r.Clone(ctx)
	uri := *r.URL
	uri.RawQuery = ""
	request.URL = &uri
	key, slug := sharedCredentials(request)
	if key != "" || slug != "" {
		return domain.Actor{}, &domain.Fault{Kind: domain.Forbidden, Message: "Forbidden"}
	}
	session, apiKey := credentials(request)
	actor, e := identity.Authenticate(ctx, session, apiKey)
	if e == nil {
		e = identity.Authorize(actor, "all", false)
	}
	return actor, e
}
