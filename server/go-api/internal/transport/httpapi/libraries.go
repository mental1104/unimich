package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"strings"
)

// libraryBody 保存创建/更新 DTO，指针区分数组缺失与显式 []；路径不做自动 trim 或规范化。
type libraryBody struct {
	OwnerID  string    `json:"ownerId"`
	Name     *string   `json:"name"`
	Paths    *[]string `json:"importPaths"`
	Patterns *[]string `json:"exclusionPatterns"`
}

// libraryResponse 保留源无 assets 加载时 assetCount=0，实际资源统计使用独立接口。
type libraryResponse struct {
	ID         string   `json:"id"`
	OwnerID    string   `json:"ownerId"`
	Name       string   `json:"name"`
	AssetCount int      `json:"assetCount"`
	Paths      []string `json:"importPaths"`
	Patterns   []string `json:"exclusionPatterns"`
	Created    string   `json:"createdAt"`
	Updated    string   `json:"updatedAt"`
	Refreshed  *string  `json:"refreshedAt"`
}

// libraryDTO 将 row 转为原顶层 JS 毫秒日期投影，refreshedAt 未刷新时为 null。
func libraryDTO(row domain.Library) libraryResponse {
	return libraryResponse{ID: row.ID, OwnerID: row.OwnerID, Name: row.Name, Paths: row.ImportPaths, Patterns: row.ExclusionPatterns, Created: dateTime(row.CreatedAt), Updated: dateTime(row.UpdatedAt), Refreshed: nullableDate(row.RefreshedAt)}
}

// libraryStrings 校验 values 的 128 个上限、JS trim 空串和完全相同的重复值；保留原字符串供后续路径检查。
func libraryStrings(values *[]string) bool {
	if values == nil {
		return true
	}
	if len(*values) > 128 {
		return false
	}
	seen := map[string]bool{}
	for _, v := range *values {
		trimmed := strings.Trim(v, "\u0009\u000a\u000b\u000c\u000d \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
		if trimmed == "" || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

// libraryPatch 校验 body 的已知可选值，空 patch 保留给应用执行原空更新错误。
func libraryPatch(body libraryBody) (domain.LibraryPatch, error) {
	if body.Name != nil && *body.Name == "" || !libraryStrings(body.Paths) || !libraryStrings(body.Patterns) {
		return domain.LibraryPatch{}, invalidBody()
	}
	return domain.LibraryPatch{Name: body.Name, ImportPaths: body.Paths, ExclusionPatterns: body.Patterns}, nil
}

// libraryID 校验 r 的 v4 库 ID；validate 原行为也只校验格式而不验证库是否存在。
func libraryID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return "", invalidBody()
	}
	return id, nil
}

// libraryRoutes 注册 r 上原九个入口及管理员/scope 规则；validate 的缺省权限为 all。
func (s *Server) libraryRoutes(r chi.Router) {
	s.route(r, "GET", "/api/libraries", "library.read", true, s.libraryList)
	s.route(r, "POST", "/api/libraries", "library.create", true, s.libraryCreate)
	s.route(r, "GET", "/api/libraries/{id}", "library.read", true, s.libraryGet)
	s.route(r, "PUT", "/api/libraries/{id}", "library.update", true, s.libraryUpdate)
	s.route(r, "PATCH", "/api/libraries/{id}", "library.update", true, s.libraryUpdate)
	s.route(r, "DELETE", "/api/libraries/{id}", "library.delete", true, s.libraryDelete)
	s.route(r, "POST", "/api/libraries/{id}/validate", "all", true, s.libraryValidate)
	s.route(r, "GET", "/api/libraries/{id}/statistics", "library.statistics", true, s.libraryStats)
	s.route(r, "POST", "/api/libraries/{id}/scan", "library.update", true, s.libraryScan)
}

// libraryList 为已验证管理员 actor 向 w 返回有效库列表；r 提供本次 context。
func (s *Server) libraryList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, e := s.libraries.List(r.Context())
	if e != nil {
		return e
	}
	result := make([]libraryResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, libraryDTO(row))
	}
	writeJSON(w, 200, result)
	return nil
}

// libraryCreate 验证 r 的创建 DTO，owner 可为另一账号；actor 管理员身份已检查，w 返回 201。
func (s *Server) libraryCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body libraryBody
	if e := decode(r, &body); e != nil {
		return e
	}
	if !validID(body.OwnerID) {
		return invalidBody()
	}
	p, e := libraryPatch(body)
	if e != nil {
		return e
	}
	row, e := s.libraries.Create(r.Context(), body.OwnerID, p)
	if e != nil {
		return e
	}
	writeJSON(w, 201, libraryDTO(row))
	return nil
}

// libraryGet 为 actor 读取 r 的库 ID 并向 w 返回摘要，不加载资产。
func (s *Server) libraryGet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := libraryID(r)
	if e != nil {
		return e
	}
	row, e := s.libraries.Get(r.Context(), id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, libraryDTO(row))
	return nil
}

// libraryUpdate 为 actor 解码 r 的原 PUT/PATCH 输入并向 w 返回更新后库；未知 ownerId 被忽略。
func (s *Server) libraryUpdate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := libraryID(r)
	if e != nil {
		return e
	}
	var body struct {
		Name     *string   `json:"name"`
		Paths    *[]string `json:"importPaths"`
		Patterns *[]string `json:"exclusionPatterns"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	p, e := libraryPatch(libraryBody{Name: body.Name, Paths: body.Paths, Patterns: body.Patterns})
	if e != nil {
		return e
	}
	row, e := s.libraries.Update(r.Context(), id, p)
	if e != nil {
		return e
	}
	writeJSON(w, 200, libraryDTO(row))
	return nil
}

// libraryDelete 为 actor 删除 r 的库引用并安排原 worker，w 的 204 不表示文件已被删除。
func (s *Server) libraryDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := libraryID(r)
	if e != nil {
		return e
	}
	if e = s.libraries.Delete(r.Context(), id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// libraryValidate 为 actor 验证 r 的 paths，源接口忽略库存在性与 exclusionPatterns 业务匹配。
func (s *Server) libraryValidate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if _, e := libraryID(r); e != nil {
		return e
	}
	var body struct {
		Paths    *[]string `json:"importPaths"`
		Patterns *[]string `json:"exclusionPatterns"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if !libraryStrings(body.Paths) || !libraryStrings(body.Patterns) {
		return invalidBody()
	}
	paths := []string{}
	if body.Paths != nil {
		paths = *body.Paths
	}
	rows, e := s.libraries.Validate(r.Context(), paths)
	if e != nil {
		return e
	}
	writeJSON(w, 200, struct {
		Paths []domain.LibraryPathValidation `json:"importPaths"`
	}{rows})
	return nil
}

// libraryStats 为 actor 查询 r 的真实资源统计并向 w 返回原整数字段。
func (s *Server) libraryStats(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := libraryID(r)
	if e != nil {
		return e
	}
	row, e := s.libraries.Statistics(r.Context(), id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, row)
	return nil
}

// libraryScan 为 actor 将 r 的库 ID 投递原扫描任务，w 返回原 204。
func (s *Server) libraryScan(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := libraryID(r)
	if e != nil {
		return e
	}
	if e = s.libraries.Scan(r.Context(), id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}
