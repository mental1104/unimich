package httpapi

import (
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"unicode"
)

// futoProxyTrusted 按原 loopback 加 IMMICH_TRUSTED_PROXIES 判断连接地址；未配置时采用原 linklocal/uniquelocal 默认。
// 只看直接对端，不把未经信任的 X-Forwarded-For 当作代理身份。
func futoProxyTrusted(remote string) bool {
	host, _, e := net.SplitHostPort(remote)
	if e != nil {
		host = remote
	}
	addr, e := netip.ParseAddr(host)
	if e != nil {
		return false
	}
	addr = addr.Unmap()
	if addr.IsLoopback() {
		return true
	}
	raw := os.Getenv("IMMICH_TRUSTED_PROXIES")
	if raw == "" {
		return addr.IsPrivate() || addr.IsLinkLocalUnicast()
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if ip, e := netip.ParseAddr(part); e == nil && ip.Unmap() == addr {
			return true
		}
		if prefix, e := netip.ParsePrefix(part); e == nil {
			if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
				prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
			}
			if prefix.Contains(addr) {
				return true
			}
		}
	}
	return false
}

// requestProtocol 从r的实际TLS及直接对端信任规则取得原Express协议；多值只取首项，不归一化大小写。
// 未信任的转发头不能改变协议，X-Forwarded-For也不能让直接对端变成可信。
func requestProtocol(r *http.Request) string {
	protocol := "http"
	if r.TLS != nil {
		protocol = "https"
	}
	if futoProxyTrusted(r.RemoteAddr) {
		if forwarded := r.Header.Get("X-Forwarded-Proto"); forwarded != "" {
			protocol = strings.TrimSpace(strings.SplitN(forwarded, ",", 2)[0])
		}
	}
	return protocol
}

// requestHost 沿原Express规则读取r.Host；仅信任直接对端时使用首个X-Forwarded-Host，保留端口。
// 单值不额外修剪，多值仅去除首项尾空白；最终URL合法性由原元信息构建边界处理。
func requestHost(r *http.Request) string {
	if forwarded := r.Header.Get("X-Forwarded-Host"); forwarded != "" && futoProxyTrusted(r.RemoteAddr) {
		if first, _, multiple := strings.Cut(forwarded, ","); multiple {
			return strings.TrimRightFunc(first, unicode.IsSpace)
		}
		return forwarded
	}
	return r.Host
}

// futoRequestSecure 对r保留原request.secure的严格https判断；供普通登录和FUTO共用，避免代理规则分叉。
func futoRequestSecure(r *http.Request) bool { return requestProtocol(r) == "https" }
