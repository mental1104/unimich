package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// sharedDetailAssetResponse 按原分享详情隐藏 owner，不把私有任务和人物加载到匿名响应。
type sharedDetailAssetResponse struct {
	assetResponse
	Owner *userResponse `json:"owner,omitempty"`
}

// sanitizedSharedAsset 是原关闭 showMetadata 时的精简媒体 DTO，不能留下路径/EXIF/标签等字段。
type sanitizedSharedAsset struct {
	ID            string  `json:"id"`
	Type          string  `json:"type"`
	MIME          string  `json:"originalMimeType"`
	Thumbhash     *string `json:"thumbhash"`
	LocalDateTime string  `json:"localDateTime"`
	Duration      *int32  `json:"duration"`
	LivePhotoID   *string `json:"livePhotoVideoId"`
	HasMetadata   bool    `json:"hasMetadata"`
	Width         *int32  `json:"width"`
	Height        *int32  `json:"height"`
}

// sanitizedAsset 从 dto 的公开媒体字段生成原精简形状，保留 null 和调用者已有日期文本。
func sanitizedAsset(dto assetResponse) sanitizedSharedAsset {
	return sanitizedSharedAsset{ID: dto.ID, Type: dto.Type, MIME: dto.MIME, Thumbhash: dto.Thumbhash, LocalDateTime: dto.LocalDateTime, Duration: dto.Duration, LivePhotoID: dto.LivePhotoVideoID, Width: dto.Width, Height: dto.Height}
}

// assetViewDTO 将 row 按 actor 分享策略映射；普通用户继续使用原详情 DTO，匿名不返回 owner/任务/人物。
func assetViewDTO(row domain.AssetDetail, actor domain.Actor) any {
	dto := assetDTO(row, actor)
	// 只有允许查看 EXIF 的单张照片详情返回拍摄参数和直方图，避免扩大列表及同步响应。
	if row.Type == "IMAGE" && dto.EXIF != nil && (actor.SharedLink == nil || actor.SharedLink.ShowMetadata) {
		dto.EXIF.Capture = row.EXIF.Capture
		dto.EXIF.Histogram = row.EXIF.Histogram
	}
	if actor.SharedLink == nil {
		return dto
	}
	if !actor.SharedLink.ShowMetadata {
		return sanitizedAsset(dto)
	}
	dto.People = []assetPersonResponse{}
	dto.Tasks = nil
	return sharedDetailAssetResponse{assetResponse: dto}
}

// sharedEmbeddedAsset 将 m 的 PG 嵌套投影映射为原分享资产；始终省略 owner/stack/tags，不把上传者整库关联混入。
func sharedEmbeddedAsset(m domain.StackMember, actor domain.Actor) any {
	dto := assetDTO(m.Asset, actor)
	dto.CreatedAt = m.CreatedText
	dto.UpdatedAt = m.UpdatedText
	dto.FileCreatedAt = m.FileCreatedText
	dto.FileModifiedAt = m.FileModifiedText
	dto.LocalDateTime = m.LocalText
	if actor.SharedLink != nil && !actor.SharedLink.ShowMetadata {
		return sanitizedAsset(dto)
	}
	dto.People = []assetPersonResponse{}
	dto.Tasks = nil
	return stackAssetResponse{assetResponse: dto}
}

// sharedLinkDTO 保留原分享响应及三种加载形状，只有 showMetadata 策略控制嵌套媒体，不把令牌写日志。
func sharedLinkDTO(view domain.SharedLinkView, actor domain.Actor) map[string]any {
	l := view.Link
	assets := make([]any, 0, len(view.Assets))
	for _, m := range view.Assets {
		assets = append(assets, sharedEmbeddedAsset(m, actor))
	}
	result := map[string]any{"id": l.ID, "description": l.Description, "password": l.Password, "userId": l.UserID, "key": base64.RawURLEncoding.EncodeToString(l.Key), "type": l.Type, "createdAt": dateTime(l.CreatedAt), "expiresAt": nullableDate(l.ExpiresAt), "assets": assets, "allowUpload": l.AllowUpload, "allowDownload": l.AllowDownload, "showMetadata": l.ShowMetadata, "slug": l.Slug}
	if a := view.Album; a != nil {
		dto := albumDTO(a.View)
		dto.CreatedAt = a.CreatedText
		dto.UpdatedAt = a.UpdatedText
		dto.HasSharedLink = true
		dto.Shared = true
		dto.LastModified = nil
		dto.Contributors = nil
		dto.Tags = nil
		if !a.HasMetadata {
			dto.AssetCount = 0
			dto.Start = nil
			dto.End = nil
		}
		if actor.SharedLink != nil {
			dto.Users = []albumMemberResponse{}
		} else {
			for i := range dto.Users {
				dto.Users[i].User.ProfileChangedAt = a.ProfileDates[dto.Users[i].User.ID]
			}
		}
		result["album"] = dto
	}
	return result
}

// sharedLinkRoutes 注册九个原分享管理/登录入口，me/login 允许独立分享身份。
func (s *Server) sharedLinkRoutes(r chi.Router) {
	s.route(r, "GET", "/api/shared-links", "sharedLink.read", false, s.listSharedLinks)
	s.route(r, "POST", "/api/shared-links", "sharedLink.create", false, s.createSharedLink)
	s.route(r, "GET", "/api/shared-links/me", "all", false, s.mySharedLink)
	s.route(r, "POST", "/api/shared-links/login", "all", false, s.loginSharedLink)
	s.route(r, "GET", "/api/shared-links/{id}", "sharedLink.read", false, s.getSharedLink)
	s.route(r, "PATCH", "/api/shared-links/{id}", "sharedLink.update", false, s.updateSharedLink)
	s.route(r, "DELETE", "/api/shared-links/{id}", "sharedLink.delete", false, s.deleteSharedLink)
	s.route(r, "PUT", "/api/shared-links/{id}/assets", "sharedLink.update", false, s.changeSharedAssets)
	s.route(r, "DELETE", "/api/shared-links/{id}/assets", "sharedLink.update", false, s.changeSharedAssets)
}

// sharedCredentials 按原 header 优先于 query 提取 key/slug；key 认证优先，不回退到同请求的 owner session。
func sharedCredentials(r *http.Request) (string, string) {
	key := r.Header.Get("x-immich-share-key")
	if key == "" {
		key = r.URL.Query().Get("key")
	}
	slug := r.Header.Get("x-immich-share-slug")
	if slug == "" {
		slug = r.URL.Query().Get("slug")
	}
	return key, slug
}

// sharedRouteEnabled 仅开放已接入真实资源范围检查的分享入口；其余既有匿名能力仍在后续阶段补齐。
func sharedRouteEnabled(method, path string) bool {
	if strings.HasPrefix(path, "/api/fork/insta360-preview/") {
		return true
	}
	if path == "/api/shared-links/me" || path == "/api/shared-links/login" {
		return true
	}
	if method == "POST" && (path == "/api/assets" || path == "/api/download/info" || path == "/api/download/archive" || path == "/api/search/metadata") {
		return true
	}
	if method == "DELETE" && path == "/api/assets/{id}/video/stream/{sessionId}" {
		return true
	}
	if method == "GET" || method == "HEAD" {
		switch path {
		case "/api/timeline/buckets", "/api/timeline/bucket", "/api/assets/{id}/video/stream/main.m3u8", "/api/assets/{id}/video/stream/{sessionId}/{variantIndex}/playlist.m3u8", "/api/assets/{id}/video/stream/{sessionId}/{variantIndex}/{filename}", "/api/albums/{id}", "/api/albums/{id}/map-markers", "/api/assets/{id}", "/api/assets/{id}/original", "/api/assets/{id}/thumbnail", "/api/assets/{id}/video/playback":
			return true
		}
	}
	return false
}

// parseSharedTime 保留原 Zod ISO datetime 的秒/分钟精度与 offset 输入，输出 JS Date 的毫秒精度；非法日期返回错误。
func parseSharedTime(value string) (time.Time, error) {
	t, e := time.Parse(time.RFC3339Nano, value)
	if e != nil {
		t, e = time.Parse("2006-01-02T15:04Z07:00", value)
	}
	return t.Truncate(time.Millisecond), e
}

// sharedBody 校验 r 的精确创建/修改字段；create 要求合法 type 和对应资源，未知字段按原忽略。
func sharedBody(r *http.Request, create bool) (domain.SharedLinkCreate, domain.SharedLinkPatch, error) {
	var raw map[string]json.RawMessage
	var input domain.SharedLinkCreate
	var p domain.SharedLinkPatch
	if e := decode(r, &raw); e != nil {
		return input, p, e
	}
	if create {
		if e := requiredInput(raw, inputRequirement{Name: "type", Choices: []string{"ALBUM", "INDIVIDUAL"}}); e != nil {
			return input, p, e
		}
	}
	if raw == nil {
		return input, p, invalidBody()
	}
	input.Link.AllowUpload = true
	input.Link.AllowDownload = true
	input.Link.ShowMetadata = true
	for field, value := range raw {
		null := string(value) == "null"
		switch field {
		case "type":
			if !create {
				continue
			}
			if json.Unmarshal(value, &input.Link.Type) != nil || !oneOf(input.Link.Type, "ALBUM", "INDIVIDUAL") {
				return input, p, invalidBody()
			}
		case "assetIds":
			if !create {
				continue
			}
			if null || json.Unmarshal(value, &input.AssetIDs) != nil || !albumIDs(input.AssetIDs) {
				return input, p, invalidBody()
			}
		case "albumId":
			if !create {
				continue
			}
			var id string
			if null || json.Unmarshal(value, &id) != nil || !validID(id) {
				return input, p, invalidBody()
			}
			input.Link.AlbumID = &id
		case "description", "password", "slug":
			var text *string
			if !null {
				var decoded string
				if json.Unmarshal(value, &decoded) != nil {
					return input, p, invalidBody()
				}
				text = &decoded
			}
			switch field {
			case "description":
				p.SetDescription = true
				p.Description = text
				input.Link.Description = text
			case "password":
				p.SetPassword = true
				p.Password = text
				input.Link.Password = text
			case "slug":
				p.Slug = text
				input.Link.Slug = text
			}
		case "expiresAt":
			p.SetExpires = true
			if !null {
				var text string
				if json.Unmarshal(value, &text) != nil {
					return input, p, invalidBody()
				}
				t, e := parseSharedTime(text)
				if e != nil {
					return input, p, invalidBody()
				}
				t = t.Truncate(time.Millisecond)
				p.ExpiresAt = &t
				input.Link.ExpiresAt = &t
			}
		case "allowUpload", "allowDownload", "showMetadata":
			var flag bool
			if null || json.Unmarshal(value, &flag) != nil {
				return input, p, invalidBody()
			}
			switch field {
			case "allowUpload":
				p.AllowUpload = &flag
				input.Link.AllowUpload = flag
			case "allowDownload":
				p.AllowDownload = &flag
				input.Link.AllowDownload = flag
			case "showMetadata":
				p.ShowMetadata = &flag
				input.Link.ShowMetadata = flag
			}
		}
	}
	if create {
		if input.Link.Type == "" || input.Link.Type == "ALBUM" && (input.Link.AlbumID == nil || len(input.AssetIDs) > 0) || input.Link.Type == "INDIVIDUAL" && (len(input.AssetIDs) == 0 || input.Link.AlbumID != nil) {
			return input, p, invalidBody()
		}
		if input.Link.Description != nil && *input.Link.Description == "" {
			input.Link.Description = nil
		}
		if !input.Link.ShowMetadata {
			input.Link.AllowDownload = false
		}
	}
	if p.Slug != nil && *p.Slug == "" {
		p.Slug = nil
	}
	if input.Link.Slug != nil && *input.Link.Slug == "" {
		input.Link.Slug = nil
	}
	return input, p, nil
}

// sharedID 校验 r 的 UUID v4 路径，不对原 findOrFail 额外引入集合大小写规则。
func sharedID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return "", invalidBody()
	}
	return id, nil
}

// listSharedLinks 解析 r 的原 id/albumId 过滤，为 actor 返回按创建时间倒序的封面列表。
func (s *Server) listSharedLinks(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var id, album *string
	for field, target := range map[string]**string{"id": &id, "albumId": &album} {
		if values, ok := r.URL.Query()[field]; ok {
			if len(values) != 1 || !validID(values[0]) {
				return invalidBody()
			}
			*target = &values[0]
		}
	}
	views, e := s.sharedLinks.List(r.Context(), actor, id, album)
	if e != nil {
		return e
	}
	result := make([]map[string]any, 0, len(views))
	for _, view := range views {
		result = append(result, sharedLinkDTO(view, actor))
	}
	writeJSON(w, 200, result)
	return nil
}

// createSharedLink 校验 r 后为 actor 创建链接，向 w 返回原 201 及 mutation 资产形状。
func (s *Server) createSharedLink(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	input, _, e := sharedBody(r, true)
	if e != nil {
		return e
	}
	view, e := s.sharedLinks.Create(r.Context(), actor, input)
	if e != nil {
		return e
	}
	writeJSON(w, 201, sharedLinkDTO(view, actor))
	return nil
}

// getSharedLink 为 actor 读取 r 的 id，过期链接仍可由拥有者管理。
func (s *Server) getSharedLink(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := sharedID(r)
	if e != nil {
		return e
	}
	view, e := s.sharedLinks.Get(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, sharedLinkDTO(view, actor))
	return nil
}

// updateSharedLink 为 actor 修改 r 的 id，省略 slug 仍清空，向 w 返回原 mutation 形状。
func (s *Server) updateSharedLink(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := sharedID(r)
	if e != nil {
		return e
	}
	_, p, e := sharedBody(r, false)
	if e != nil {
		return e
	}
	view, e := s.sharedLinks.Update(r.Context(), actor, id, p)
	if e != nil {
		return e
	}
	writeJSON(w, 200, sharedLinkDTO(view, actor))
	return nil
}

// deleteSharedLink 为 actor 撤销 r 的 id，向 w 返回 204，不删除原资源。
func (s *Server) deleteSharedLink(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := sharedID(r)
	if e != nil {
		return e
	}
	if e = s.sharedLinks.Delete(r.Context(), actor, id); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// changeSharedAssets 解析 r 的 assetIds，为 actor 执行原 individual 增减并向 w 返回逐项 assetId 结果。
func (s *Server) changeSharedAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := sharedID(r)
	if e != nil {
		return e
	}
	ids, e := stackIDsBody(r, "assetIds", 0)
	if e != nil {
		return e
	}
	result, e := s.sharedLinks.Assets(r.Context(), actor, id, ids, r.Method == "DELETE")
	if e != nil {
		return e
	}
	writeJSON(w, 200, result)
	return nil
}

// sharedTokens 读取 r 中百分号编码的原多链接 Cookie，仅用于当前分享密码确认，不记录字符串。
func sharedTokens(r *http.Request) []string {
	cookie, e := r.Cookie("immich_shared_link_token")
	if e != nil {
		return nil
	}
	text, e := url.PathUnescape(cookie.Value)
	if e != nil {
		return nil
	}
	return strings.Split(text, ",")
}

// mySharedLink 为 actor 校验 r 的密码 Cookie，向 w 返回当前匿名分享；普通用户身份返回 403。
func (s *Server) mySharedLink(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	view, e := s.sharedLinks.Mine(r.Context(), actor, sharedTokens(r))
	if e != nil {
		return e
	}
	writeJSON(w, 200, sharedLinkDTO(view, actor))
	return nil
}

// loginSharedLink 校验 r 的密码，向 w 合并一日 HttpOnly/Lax Cookie 并返回当前分享，不把 Cookie 写入证据日志。
func (s *Server) loginSharedLink(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body map[string]json.RawMessage
	if e := decode(r, &body); e != nil {
		return e
	}
	if e := requiredInput(body, inputRequirement{Name: "password", Type: "string"}); e != nil {
		return e
	}
	raw, ok := body["password"]
	var password string
	if !ok || string(raw) == "null" || json.Unmarshal(raw, &password) != nil {
		return invalidBody()
	}
	view, token, e := s.sharedLinks.Login(r.Context(), actor, password)
	if e != nil {
		return e
	}
	tokens := sharedTokens(r)
	found := false
	for _, existing := range tokens {
		if existing == token {
			found = true
		}
	}
	if !found {
		tokens = append(tokens, token)
	}
	http.SetCookie(w, &http.Cookie{Name: "immich_shared_link_token", Value: encodeFilename(strings.Join(tokens, ",")), Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: futoRequestSecure(r), MaxAge: 86400, Expires: time.Now().Add(24 * time.Hour)})
	writeJSON(w, 201, sharedLinkDTO(view, actor))
	return nil
}
