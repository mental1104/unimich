package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"strings"
)

// assetFileResponse 显式列出原文件公开字段，时间按 JavaScript 毫秒 UTC 编码。
type assetFileResponse struct {
	ID            string `json:"id"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
	Type          string `json:"type"`
	Path          string `json:"path"`
	IsEdited      bool   `json:"isEdited"`
	IsProgressive bool   `json:"isProgressive"`
	IsTransparent bool   `json:"isTransparent"`
}

// assetFileDTO 转换已授权 file 的公开字段，不输出资产 ID 或内部审计标识。
func assetFileDTO(file domain.AssetFileRecord) assetFileResponse {
	return assetFileResponse{ID: file.ID, CreatedAt: dateTime(file.CreatedAt), UpdatedAt: dateTime(file.UpdatedAt), Type: file.Type, Path: file.Path, IsEdited: file.IsEdited, IsProgressive: file.IsProgressive, IsTransparent: file.IsTransparent}
}

// assetFileRoutes 为 r 注册四个原契约及下载 HEAD 别名；列表只要求原 assetFile.read scope。
func (s *Server) assetFileRoutes(r chi.Router) {
	s.route(r, "GET", "/api/asset-files", "assetFile.read", false, s.searchAssetFiles)
	s.route(r, "GET", "/api/asset-files/{id}", "assetFile.read", false, s.registeredAssetFile)
	s.route(r, "DELETE", "/api/asset-files/{id}", "assetFile.delete", false, s.deleteAssetFile)
	for _, method := range []string{"GET", "HEAD"} {
		s.route(r, method, "/api/asset-files/{id}/download", "assetFile.download", false, s.downloadAssetFile)
	}
}

// assetFileQuery 校验 r 的原查询字段，保留多个错误顺序和 false 筛选，不接受重复字段数组。
func assetFileQuery(r *http.Request) (domain.AssetFileQuery, error) {
	query := domain.AssetFileQuery{}
	issues := []domain.ValidationIssue{}
	values := r.URL.Query()
	for _, field := range []string{"assetId", "type", "isEdited", "isProgressive", "isTransparent"} {
		items, exists := values[field]
		if !exists {
			if field == "assetId" {
				issues = append(issues, hlsIssues(queueTypeIssue("string", "undefined", []string{field}))...)
			}
			continue
		}
		if len(items) != 1 {
			issues = append(issues, hlsIssues(queueTypeIssue("string", "array", []string{field}))...)
			continue
		}
		value := items[0]
		switch field {
		case "assetId":
			query.AssetID = value
			if !validID(value) {
				issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "uuid", Pattern: "/^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-4[0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12})$/", Path: []string{field}, Message: "Invalid UUID"})
			}
		case "type":
			allowed := []string{"fullsize", "preview", "thumbnail", "sidecar", "encoded_video"}
			valid := false
			for _, item := range allowed {
				if item == value {
					valid = true
					break
				}
			}
			if !valid {
				issues = append(issues, domain.ValidationIssue{Code: "invalid_value", Values: allowed, Path: []string{field}, Message: "Invalid option: expected one of \"" + strings.Join(allowed, "\"|\"") + "\""})
			} else {
				query.Type = &value
			}
		default:
			if value != "true" && value != "false" {
				issues = append(issues, domain.ValidationIssue{Code: "invalid_value", Expected: "stringbool", Values: []string{"true", "false"}, Path: []string{field}, Message: "Invalid option: expected one of \"true\"|\"false\""})
				continue
			}
			enabled := value == "true"
			switch field {
			case "isEdited":
				query.IsEdited = &enabled
			case "isProgressive":
				query.IsProgressive = &enabled
			case "isTransparent":
				query.IsTransparent = &enabled
			}
		}
	}
	return query, hlsValidation(issues)
}

// searchAssetFiles 根据 r 查询 actor 具有资产读取范围的文件，空集仍返回 JSON 数组。
func (s *Server) searchAssetFiles(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	query, e := assetFileQuery(r)
	if e != nil {
		return e
	}
	files, e := s.assetFiles.Search(r.Context(), actor, query)
	if e != nil {
		return e
	}
	out := make([]assetFileResponse, 0, len(files))
	for _, file := range files {
		out = append(out, assetFileDTO(file))
	}
	writeJSON(w, 200, out)
	return nil
}

// registeredAssetFile 返回 r 中 id 的 actor 本人文件元数据，UUID 错误沿用原明细。
func (s *Server) registeredAssetFile(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	file, e := s.assetFiles.Get(r.Context(), actor, chi.URLParam(r, "id"))
	if e != nil {
		return e
	}
	writeJSON(w, 200, assetFileDTO(file))
	return nil
}

// deleteAssetFile 删除 actor 本人 r.id 的非 sidecar 文件引用；成功 204 只表示原任务已投递。
func (s *Server) deleteAssetFile(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	if e := s.assetFiles.Delete(r.Context(), actor, chi.URLParam(r, "id")); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// downloadAssetFile 打开 actor 本人 r.id 的文件，保留原私有缓存、文件名、条件和 Range 语义。
func (s *Server) downloadAssetFile(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	download, e := s.assetFiles.Download(r.Context(), actor, chi.URLParam(r, "id"))
	if e != nil {
		return e
	}
	return serveMediaDownload(w, r, download)
}
