package httpapi

import (
	"context"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// serverInfoRoutes 为 r 注册真实服务器与配置入口；管理写入使用独立的新旧权限并执行原生用例。
func (s *Server) serverInfoRoutes(r chi.Router) {
	s.route(r, "GET", "/api/users", "user.read", false, s.publicUsers)
	s.route(r, "GET", "/api/users/{id}", "user.read", false, s.publicUser)
	for path, kind := range map[string]string{"admin-onboarding": "admin-onboarding", "reverse-geocoding-state": "reverse-geocoding-state", "version-check-state": "version-check"} {
		s.route(r, "GET", "/api/system-metadata/"+path, "systemMetadata.read", true, s.authenticatedServerInfo(kind))
	}
	s.route(r, "POST", "/api/system-metadata/admin-onboarding", "systemMetadata.update", true, s.updateAdminOnboarding)
	for path, kind := range map[string]string{"/api/server/version-history": "history", "/api/server/features": "features", "/api/server/config": "legacy", "/api/server/media-types": "media", "/api/public/config": "public", "/api/public/config/defaults": "public-defaults"} {
		r.Get(path, s.publicServerInfo(kind))
	}
	for _, item := range []struct {
		path, permission, kind string
		admin                  bool
	}{{"/api/server/about", "server.about", "about", false}, {"/api/server/storage", "server.storage", "storage", false}, {"/api/server/statistics", "server.statistics", "statistics", true}, {"/api/server/apk-links", "server.apkLinks", "apk", false}, {"/api/server/version-check", "server.versionCheck", "version-check", false}, {"/api/config", "userConfig.read", "user", false}, {"/api/config/defaults", "userConfig.read", "user-defaults", false}, {"/api/admin/config", "adminConfig.read", "admin", true}, {"/api/admin/config/defaults", "adminConfig.read", "admin-defaults", true}, {"/api/system-config", "systemConfig.read", "admin", true}, {"/api/system-config/defaults", "systemConfig.read", "admin-defaults", true}} {
		s.route(r, "GET", item.path, item.permission, item.admin, s.authenticatedServerInfo(item.kind))
	}
	s.route(r, "PUT", "/api/admin/config", "adminConfig.update", true, s.updateServerConfig)
	s.route(r, "PUT", "/api/system-config", "systemConfig.update", true, s.updateServerConfig)
	s.route(r, "GET", "/api/system-config/storage-template-options", "systemConfig.read", true, s.authenticatedServerInfo("storage-options"))
	r.Get("/custom.css", s.customCSS)
}

// serverInfoValue 为 kind 返回 ctx 下的真实用例结果；kind 仅来自上方静态路由，不由请求任意指定。
func (s *Server) serverInfoValue(ctx context.Context, kind string) (any, error) {
	switch kind {
	case "admin-onboarding":
		return s.serverInfo.Metadata(ctx, "admin-onboarding", map[string]any{"isOnboarded": false})
	case "reverse-geocoding-state":
		return s.serverInfo.Metadata(ctx, "reverse-geocoding-state", map[string]any{"lastUpdate": nil, "lastImportFileName": nil})
	case "storage-options":
		return s.serverInfo.StorageOptions(), nil
	case "history":
		rows, e := s.serverInfo.Versions(ctx)
		if e != nil {
			return nil, e
		}
		result := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			result = append(result, map[string]any{"id": r.ID, "createdAt": dateTime(r.CreatedAt), "version": r.Version})
		}
		return result, nil
	case "features":
		return s.serverInfo.Features(ctx)
	case "legacy":
		return s.serverInfo.LegacyConfig(ctx)
	case "media":
		return s.serverInfo.MediaTypes(), nil
	case "about":
		return s.serverInfo.About(ctx)
	case "storage":
		return s.serverInfo.Storage(ctx)
	case "statistics":
		return s.serverInfo.Statistics(ctx)
	case "version-check":
		return s.serverInfo.Metadata(ctx, "version-check-state", map[string]any{"checkedAt": nil, "releaseVersion": nil})
	case "apk":
		base := "https://github.com/immich-app/immich/releases/download/v3.4.2/"
		return map[string]string{"arm64v8a": base + "app-arm64-v8a-release.apk", "armeabiv7a": base + "app-armeabi-v7a-release.apk", "universal": base + "app-release.apk", "x86_64": base + "app-x86_64-release.apk"}, nil
	case "public-defaults":
		return s.serverInfo.Configuration(ctx, "public", true)
	case "user-defaults":
		return s.serverInfo.Configuration(ctx, "user", true)
	case "admin-defaults":
		return s.serverInfo.Configuration(ctx, "admin", true)
	default:
		return s.serverInfo.Configuration(ctx, kind, false)
	}
}

// publicServerInfo 固定 kind 并返回匿名处理器，r 取消会传播查询；错误沿用原 HTTP 错误映射。
func (s *Server) publicServerInfo(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value, e := s.serverInfoValue(r.Context(), kind)
		if e != nil {
			writeError(w, e)
			return
		}
		writeJSON(w, 200, value)
	}
}

// authenticatedServerInfo 返回 kind 的认证处理器；actor 的 scope/admin 检查由统一 route 完成。
func (s *Server) authenticatedServerInfo(kind string) endpoint {
	return func(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
		value, e := s.serverInfoValue(r.Context(), kind)
		if e != nil {
			return e
		}
		writeJSON(w, 200, value)
		return nil
	}
}

// customCSS 从当前配置读取主题文本，r的取消传播到元数据读取；保留原文本ETag、HEAD/304及压缩，不把CSS当JSON。
func (s *Server) customCSS(w http.ResponseWriter, r *http.Request) {
	config, e := s.serverInfo.Configuration(r.Context(), "admin", false)
	if e != nil {
		writeError(w, e)
		return
	}
	theme, _ := config["theme"].(map[string]any)
	css, _ := theme["customCss"].(string)
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	panoramaTextHeaders(w, []byte(css))
	if panoramaFresh(r, w.Header().Get("ETag")) {
		w.Header().Del("Content-Type")
		w.Header().Del("Content-Length")
		w.Header().Del("Vary")
		w.WriteHeader(304)
		return
	}
	stream := photoEditCompression(w, r, int64(len(css)))
	w.WriteHeader(200)
	if stream != nil {
		_ = http.NewResponseController(w).Flush()
	}
	if r.Method == "HEAD" {
		return
	}
	if stream != nil {
		_, _ = stream.Write([]byte(css))
		_ = stream.Close()
	} else {
		_, _ = w.Write([]byte(css))
	}
}

// updateServerConfig 解码 r 的完整管理配置，actor 已通过管理员和相应新/旧 scope 校验，向 w 返回实际持久化后配置。
func (s *Server) updateServerConfig(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var input map[string]any
	if e := decode(r, &input); e != nil {
		return e
	}
	result, e := s.serverInfo.UpdateConfiguration(r.Context(), input)
	if e != nil {
		return e
	}
	writeJSON(w, 200, result)
	return nil
}
