package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
	"strings"
)

// albumMemberBody 保留创建时角色缺失与分享时缺省 editor 的区别。
type albumMemberBody struct {
	UserID string  `json:"userId"`
	Role   *string `json:"role"`
}

// albumMemberResponse 只暴露成员公开资料与相册角色。
type albumMemberResponse struct {
	User userResponse `json:"user"`
	Role string       `json:"role"`
}

// albumTagResponse 保持标签路径、时间和可省略字段的现有协议。
type albumTagResponse struct {
	ID        string  `json:"id"`
	ParentID  *string `json:"parentId,omitempty"`
	Name      string  `json:"name"`
	Value     string  `json:"value"`
	CreatedAt string  `json:"createdAt"`
	UpdatedAt string  `json:"updatedAt"`
	Color     *string `json:"color,omitempty"`
}

// albumResponse 显式建模相册字段，指向列表的指针允许区分省略与显式空列表。
type albumResponse struct {
	ID            string                     `json:"id"`
	Name          string                     `json:"albumName"`
	GroupName     *string                    `json:"customGroupName"`
	Description   string                     `json:"description"`
	CreatedAt     string                     `json:"createdAt"`
	UpdatedAt     string                     `json:"updatedAt"`
	ThumbnailID   *string                    `json:"albumThumbnailAssetId"`
	Shared        bool                       `json:"shared"`
	Users         []albumMemberResponse      `json:"albumUsers"`
	HasSharedLink bool                       `json:"hasSharedLink"`
	AssetCount    int64                      `json:"assetCount"`
	Start         *string                    `json:"startDate,omitempty"`
	End           *string                    `json:"endDate,omitempty"`
	LastModified  *string                    `json:"lastModifiedAssetTimestamp,omitempty"`
	Activity      bool                       `json:"isActivityEnabled"`
	Order         string                     `json:"order"`
	Contributors  *[]domain.AlbumContributor `json:"contributorCounts,omitempty"`
	Tags          *[]albumTagResponse        `json:"tags,omitempty"`
}

// albumDTO 将 view 映射为既有响应，不把资产列表或用户密码放入相册摘要。
func albumDTO(view domain.AlbumView) albumResponse {
	a := view.Album
	result := albumResponse{ID: a.ID, Name: a.Name, GroupName: a.GroupName, CreatedAt: dateTime(a.CreatedAt), UpdatedAt: dateTime(a.UpdatedAt), ThumbnailID: a.ThumbnailID, Shared: len(view.Members) > 1 || view.HasSharedLink, Users: []albumMemberResponse{}, HasSharedLink: view.HasSharedLink, AssetCount: view.Metadata.Count, Activity: a.ActivityEnabled, Order: a.Order}
	if a.Description != nil {
		result.Description = *a.Description
	}
	for _, m := range view.Members {
		result.Users = append(result.Users, albumMemberResponse{User: userDTO(m.User), Role: m.Role})
	}
	if view.Metadata.Start != nil {
		v := dateTime(*view.Metadata.Start)
		result.Start = &v
	}
	if view.Metadata.End != nil {
		v := dateTime(*view.Metadata.End)
		result.End = &v
	}
	if view.Metadata.LastModified != nil {
		v := dateTime(*view.Metadata.LastModified)
		result.LastModified = &v
	}
	if view.Contributors != nil {
		result.Contributors = &view.Contributors
	}
	if view.Tags != nil {
		tags := make([]albumTagResponse, 0, len(view.Tags))
		for _, t := range view.Tags {
			parts := strings.Split(t.Value, "/")
			tags = append(tags, albumTagResponse{ID: t.ID, ParentID: t.ParentID, Name: parts[len(parts)-1], Value: t.Value, CreatedAt: dateTime(t.CreatedAt), UpdatedAt: dateTime(t.UpdatedAt), Color: t.Color})
		}
		result.Tags = &tags
	}
	return result
}

// albumRoutes 在 router 注册实际已实现的相册入口，权限名与原控制器保持一致。
func (s *Server) albumRoutes(router chi.Router) {
	s.route(router, "POST", "/api/fork/albums/shared-index", "album.read", false, s.sharedIndex)
	s.route(router, "GET", "/api/albums", "album.read", false, s.listAlbums)
	s.route(router, "POST", "/api/albums", "album.create", false, s.createAlbum)
	s.route(router, "GET", "/api/albums/statistics", "album.statistics", false, s.albumStatistics)
	s.route(router, "GET", "/api/albums/{id}", "album.read", false, s.getAlbum)
	s.route(router, "PATCH", "/api/albums/{id}", "album.update", false, s.updateAlbum)
	s.route(router, "DELETE", "/api/albums/{id}", "album.delete", false, s.deleteAlbum)
	s.route(router, "GET", "/api/albums/{id}/map-markers", "album.read", false, s.albumMarkers)
	s.route(router, "PUT", "/api/albums/{id}/assets", "albumAsset.create", false, s.addAlbumAssets)
	s.route(router, "DELETE", "/api/albums/{id}/assets", "albumAsset.delete", false, s.removeAlbumAssets)
	s.route(router, "PUT", "/api/albums/assets", "albumAsset.create", false, s.addAssetsToAlbums)
	s.route(router, "PUT", "/api/albums/{id}/users", "albumUser.create", false, s.addAlbumUsers)
	s.route(router, "PUT", "/api/albums/{id}/user/{userId}", "albumUser.update", false, s.updateAlbumUser)
	s.route(router, "DELETE", "/api/albums/{id}/user/{userId}", "albumUser.delete", false, s.removeAlbumUser)
}

// albumID 校验 r 的相册路径参数，阻止无效 UUID 进入数据库转换。
func albumID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return "", invalidBody()
	}
	return id, nil
}

// albumRole 验证 role 是否在现有相册角色枚举内。
func albumRole(role string) bool { return role == "owner" || role == "editor" || role == "viewer" }

// albumMembers 验证 body 成员 UUID 与角色，defaults 决定缺失角色是否使用 editor。
func albumMembers(body []albumMemberBody, defaults bool) ([]domain.AlbumMembership, error) {
	result := make([]domain.AlbumMembership, 0, len(body))
	for _, m := range body {
		role := "editor"
		if m.Role != nil {
			role = *m.Role
		} else if !defaults {
			return nil, invalidBody()
		}
		if !validID(m.UserID) || !albumRole(role) {
			return nil, invalidBody()
		}
		result = append(result, domain.AlbumMembership{UserID: m.UserID, Role: role})
	}
	return result, nil
}

// albumIDs 验证 ids 中每个资源 UUID，空列表有效但缺失是否有效由 DTO 决定。
func albumIDs(ids []string) bool {
	for _, id := range ids {
		if !validID(id) {
			return false
		}
	}
	return true
}

// albumNullable 解码 value 的可空字符串，trim/emptyNull 决定原 DTO 的字段转换。
func albumNullable(value json.RawMessage, trim, emptyNull bool) (*string, error) {
	if len(value) == 0 {
		return nil, nil
	}
	var text *string
	if e := json.Unmarshal(value, &text); e != nil {
		return nil, invalidBody()
	}
	if text != nil {
		if trim {
			v := strings.TrimSpace(*text)
			text = &v
		}
		if emptyNull && *text == "" {
			text = nil
		}
	}
	return text, nil
}

// createAlbum 校验 r 的创建 DTO，再为 actor 创建真实相册，w 接收新相册摘要。
func (s *Server) createAlbum(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		Name        *string           `json:"albumName" required:"true"`
		Description json.RawMessage   `json:"description"`
		Users       []albumMemberBody `json:"albumUsers"`
		AssetIDs    []string          `json:"assetIds"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.Name == nil || !albumIDs(body.AssetIDs) {
		return invalidBody()
	}
	members, e := albumMembers(body.Users, false)
	if e != nil {
		return e
	}
	description, e := albumNullable(body.Description, false, true)
	if e != nil {
		return e
	}
	view, e := s.albums.Create(r.Context(), actor, domain.AlbumCreate{Name: *body.Name, Description: description, Members: members, AssetIDs: body.AssetIDs})
	if e != nil {
		return e
	}
	writeJSON(w, 201, albumDTO(view))
	return nil
}

// listAlbums 先验证 r 全部过滤项，再向 w 返回 actor 可见的真实相册列表。
func (s *Server) listAlbums(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	query := domain.AlbumQuery{}
	values := r.URL.Query()
	for key, target := range map[string]**string{"id": &query.ID, "assetId": &query.AssetID} {
		if values.Has(key) {
			v := values.Get(key)
			if !validID(v) {
				return invalidBody()
			}
			*target = &v
		}
	}
	if v := values.Get("name"); v != "" {
		query.Name = &v
	}
	for key, target := range map[string]**bool{"isOwned": &query.Owned, "isShared": &query.Shared} {
		if values.Has(key) {
			value := values.Get(key)
			if value != "true" && value != "false" {
				return invalidBody()
			}
			v := value == "true"
			*target = &v
		}
	}
	views, e := s.albums.List(r.Context(), actor, query)
	if e != nil {
		return e
	}
	result := make([]albumResponse, 0, len(views))
	for _, v := range views {
		result = append(result, albumDTO(v))
	}
	writeJSON(w, 200, result)
	return nil
}

// getAlbum 校验 r 的 id，再读取 actor 获准访问的相册，写入 w。
func (s *Server) getAlbum(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := albumID(r)
	if e != nil {
		return e
	}
	view, e := s.albums.Get(r.Context(), actor, id)
	if e != nil {
		return e
	}
	dto := albumDTO(view)
	if actor.SharedLink != nil {
		dto.Users = []albumMemberResponse{}
		dto.Contributors = nil
		dto.Tags = nil
	}
	writeJSON(w, 200, dto)
	return nil
}

// updateAlbum 从 r 保留 nullable 字段出现状态，由用例检查 actor 对标签与封面的权限。
func (s *Server) updateAlbum(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := albumID(r)
	if e != nil {
		return e
	}
	var body struct {
		Name        *string         `json:"albumName"`
		Description json.RawMessage `json:"description"`
		Group       json.RawMessage `json:"customGroupName"`
		Thumbnail   *string         `json:"albumThumbnailAssetId"`
		Tags        []string        `json:"tagIds"`
		Activity    *bool           `json:"isActivityEnabled"`
		Order       *string         `json:"order"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	if !albumIDs(body.Tags) || (body.Thumbnail != nil && !validID(*body.Thumbnail)) || (body.Order != nil && *body.Order != "asc" && *body.Order != "desc") {
		return invalidBody()
	}
	description, e := albumNullable(body.Description, false, true)
	if e != nil {
		return e
	}
	group, e := albumNullable(body.Group, true, false)
	if e != nil {
		return e
	}
	view, e := s.albums.Update(r.Context(), actor, id, domain.AlbumPatch{Name: body.Name, Description: description, SetDescription: len(body.Description) > 0, GroupName: group, SetGroupName: len(body.Group) > 0, ThumbnailID: body.Thumbnail, TagIDs: body.Tags, ActivityEnabled: body.Activity, Order: body.Order})
	if e != nil {
		return e
	}
	writeJSON(w, 200, albumDTO(view))
	return nil
}

// deleteAlbum 校验 r 的 id，由用例只删除 actor 拥有的相册及关系，w 返回空响应。
func (s *Server) deleteAlbum(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := albumID(r)
	if e == nil {
		e = s.albums.Delete(r.Context(), actor, id)
	}
	if e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// albumStatistics 将 actor 的实际相册统计写入 w，r 控制查询取消。
func (s *Server) albumStatistics(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	result, e := s.albums.Statistics(r.Context(), actor)
	if e != nil {
		return e
	}
	writeJSON(w, 200, result)
	return nil
}

// albumMarkers 校验 r 的 id，将 actor 可读取相册的实际地图标记写入 w。
func (s *Server) albumMarkers(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := albumID(r)
	if e != nil {
		return e
	}
	result, e := s.albums.MapMarkers(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, result)
	return nil
}

// albumAssets 为 actor 处理 r 的相册资产引用，remove 决定增删；结果按输入顺序写入 w。
func (s *Server) albumAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor, remove bool) error {
	id, e := albumID(r)
	if e != nil {
		return e
	}
	var body struct {
		IDs []string `json:"ids" required:"true"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	if body.IDs == nil || !albumIDs(body.IDs) {
		return invalidBody()
	}
	result, e := s.albums.Assets(r.Context(), actor, id, body.IDs, remove)
	if e != nil {
		return e
	}
	writeJSON(w, 200, result)
	return nil
}

// addAlbumAssets 处理 actor 的 r 增加相册引用请求，将逐项结果写入 w。
func (s *Server) addAlbumAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.albumAssets(w, r, actor, false)
}

// removeAlbumAssets 处理 actor 的 r 移除相册引用请求，将逐项结果写入 w。
func (s *Server) removeAlbumAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.albumAssets(w, r, actor, true)
}

// addAssetsToAlbums 校验 r 的两个必填 ID 列表，向 w 返回 actor 的真实批量新增结果。
func (s *Server) addAssetsToAlbums(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		Albums []string `json:"albumIds" required:"true"`
		Assets []string `json:"assetIds" required:"true"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.Albums == nil || body.Assets == nil || !albumIDs(body.Albums) || !albumIDs(body.Assets) {
		return invalidBody()
	}
	success, reason, e := s.albums.AddToAlbums(r.Context(), actor, body.Albums, body.Assets)
	if e != nil {
		return e
	}
	writeJSON(w, 200, struct {
		Success bool   `json:"success"`
		Error   string `json:"error,omitempty"`
	}{success, reason})
	return nil
}

// addAlbumUsers 校验 r 的非空成员列表，为 actor 分享相册并将更新摘要写入 w。
func (s *Server) addAlbumUsers(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := albumID(r)
	if e != nil {
		return e
	}
	var body struct {
		Users []albumMemberBody `json:"albumUsers" required:"true"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	if len(body.Users) == 0 {
		return invalidBody()
	}
	members, e := albumMembers(body.Users, true)
	if e != nil {
		return e
	}
	view, e := s.albums.AddUsers(r.Context(), actor, id, members)
	if e != nil {
		return e
	}
	writeJSON(w, 200, albumDTO(view))
	return nil
}

// albumUserID 验证 r 的成员参数，保留原协议的 me 别名。
func albumUserID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "userId")
	if id != "me" && !validID(id) {
		return "", invalidBody()
	}
	return id, nil
}

// updateAlbumUser 从 r 验证角色，按 actor 相册权限变更成员，w 返回空响应。
func (s *Server) updateAlbumUser(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := albumID(r)
	if e != nil {
		return e
	}
	userID, e := albumUserID(r)
	if e != nil {
		return e
	}
	var body struct {
		Role *string `json:"role" required:"true" enum:"editor|owner|viewer"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	if body.Role == nil || !albumRole(*body.Role) {
		return invalidBody()
	}
	if e = s.albums.UpdateUser(r.Context(), actor, id, userID, *body.Role); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// removeAlbumUser 从 r 读取成员，由用例检查 actor 的退出或管理权限，w 返回空响应。
func (s *Server) removeAlbumUser(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := albumID(r)
	if e != nil {
		return e
	}
	userID, e := albumUserID(r)
	if e != nil {
		return e
	}
	if e = s.albums.RemoveUser(r.Context(), actor, id, userID); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

func (s *Server) sharedIndex(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		IDs []string `json:"ids" required:"true"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	for _, id := range body.IDs {
		if !validID(id) {
			return invalidBody()
		}
	}
	items, e := s.albums.SharedIndex(r.Context(), actor, body.IDs)
	if e != nil {
		return e
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, items)
	return nil
}
