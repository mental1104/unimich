package httpapi

import (
	"bytes"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

// downloadArchiveBody 保留字符串/数组 assetIds 与布尔/字符串 edited 的原输入形式。
type downloadArchiveBody struct {
	IDs    json.RawMessage `json:"assetIds"`
	Edited json.RawMessage `json:"edited"`
	Name   *string         `json:"archiveName"`
}

// downloadRoutes 为 router 注册真实下载规划与 ZIP 流，控制器 scope 均为 asset.download。
func (s *Server) downloadRoutes(router chi.Router) {
	s.route(router, "POST", "/api/download/info", "asset.download", false, s.downloadInfo)
	s.route(router, "POST", "/api/download/archive", "asset.download", false, s.downloadArchive)
}

// downloadInfo 校验 r 的可选 selector 和大小，由用例为 actor 计算实际分组，w 返回原 201。
func (s *Server) downloadInfo(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		IDs         []string `json:"assetIds"`
		AlbumID     *string  `json:"albumId"`
		UserID      *string  `json:"userId"`
		ArchiveSize *int64   `json:"archiveSize"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if !albumIDs(body.IDs) || (body.AlbumID != nil && !validID(*body.AlbumID)) || (body.UserID != nil && !validID(*body.UserID)) {
		return invalidBody()
	}
	size := int64(0)
	if body.ArchiveSize != nil {
		size = *body.ArchiveSize
		if size < 1 || size > 9007199254740991 {
			return invalidBody()
		}
	}
	plan, e := s.download.Plan(r.Context(), actor, domain.DownloadSelection{AssetIDs: body.IDs, AlbumID: body.AlbumID, UserID: body.UserID, ArchiveSize: size})
	if e != nil {
		return e
	}
	writeJSON(w, 201, plan)
	return nil
}

// decodeArchive 在 r 中支持原 JSON 或表单，返回精确 DTO；表单未知字段不参与业务。
func decodeArchive(r *http.Request) (downloadArchiveBody, error) {
	var body downloadArchiveBody
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/x-www-form-urlencoded" {
		return body, decode(r, &body)
	}
	data, e := io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
	if e != nil || len(data) > 10*1024*1024 {
		return body, invalidBody()
	}
	values, e := url.ParseQuery(string(data))
	if e != nil {
		return body, invalidBody()
	}
	if ids, exists := values["assetIds"]; exists {
		if len(ids) == 1 {
			body.IDs, _ = json.Marshal(ids[0])
		} else {
			body.IDs, _ = json.Marshal(ids)
		}
	} else if ids, exists := values["assetIds[]"]; exists {
		body.IDs, _ = json.Marshal(ids)
	}
	if edited, exists := values["edited"]; exists {
		if len(edited) != 1 {
			return body, invalidBody()
		}
		body.Edited, _ = json.Marshal(edited[0])
	}
	if name, exists := values["archiveName"]; exists {
		if len(name) != 1 {
			return body, invalidBody()
		}
		body.Name = &name[0]
	}
	return body, nil
}

// archiveIDs 将 raw 的逗号字符串或列表转为原资产列表，明确拒绝缺失/null/空字符串等无效 UUID 输入。
func archiveIDs(raw json.RawMessage) ([]string, error) {
	// 原预处理仅把字符串转成数组；缺失及其他JSON类型仍由数组校验返回明细。
	if kind := queueJSONType(raw); kind != "array" && kind != "string" {
		return nil, hlsValidation([]domain.ValidationIssue{operationTypeIssue("array", raw, []any{"assetIds"})})
	}
	var ids []string
	if len(bytes.TrimSpace(raw)) > 0 && bytes.TrimSpace(raw)[0] == '"' {
		var value string
		if e := json.Unmarshal(raw, &value); e != nil {
			return nil, invalidBody()
		}
		ids = strings.Split(value, ",")
	} else if e := json.Unmarshal(raw, &ids); e != nil {
		return nil, invalidBody()
	}
	if ids == nil || !albumIDs(ids) {
		return nil, invalidBody()
	}
	return ids, nil
}

// downloadArchive 从 r 校验 DTO 并为 actor 建立 ZIP 流；w 直接消费流，取消/写入错误会关闭生产者管道。
func (s *Server) downloadArchive(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := decodeArchive(r)
	if e != nil {
		return e
	}
	ids, e := archiveIDs(body.IDs)
	if e != nil {
		return e
	}
	edited := false
	if len(body.Edited) > 0 {
		switch string(bytes.TrimSpace(body.Edited)) {
		case "true", "\"true\"":
			edited = true
		case "false", "\"false\"":
		default:
			return invalidBody()
		}
	}
	stream, e := s.download.Archive(r.Context(), actor, ids, edited)
	if e != nil {
		return e
	}
	defer stream.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	if body.Name != nil && *body.Name != "" {
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+encodeFilename(*body.Name)+".zip")
	}
	w.WriteHeader(200)
	_, e = io.Copy(w, stream)
	if e != nil {
		panic(http.ErrAbortHandler)
	}
	return nil
}
