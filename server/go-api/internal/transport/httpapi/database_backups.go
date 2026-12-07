package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
)

var backupParamPattern = regexp.MustCompile(`^[a-zA-Z0-9_\-.]+$`)

// databaseBackupRoutes 注册原四个管理员文件入口；维护恢复入口须由独立真实维护生命周期提供。
func (s *Server) databaseBackupRoutes(r chi.Router) {
	s.route(r, "GET", "/api/admin/database-backups", "maintenance", true, s.backupList)
	s.route(r, "GET", "/api/admin/database-backups/{filename}", "backup.download", true, s.backupDownload)
	s.route(r, "HEAD", "/api/admin/database-backups/{filename}", "backup.download", true, s.backupDownload)
	s.route(r, "POST", "/api/admin/database-backups/upload", "backup.upload", true, s.backupUpload)
	s.route(r, "DELETE", "/api/admin/database-backups", "backup.delete", true, s.backupDelete)
}

// backupList 返回 actor/r 已获管理员权限的全局目录，不读取备份内容。
func (s *Server) backupList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, e := s.backups.List(r.Context())
	if e != nil {
		return e
	}
	writeJSON(w, 200, map[string]any{"backups": rows})
	return nil
}

// backupDownload 对 actor/r 校验原 FilenameParam，再以私有无缓存头发送真实文件，w 支持 Range/条件读取。
func (s *Server) backupDownload(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	name := chi.URLParam(r, "filename")
	if !backupParamPattern.MatchString(name) {
		return &domain.ValidationFault{Issues: []domain.ValidationIssue{{Origin: "string", Code: "invalid_format", Format: "regex", Pattern: `/^[a-zA-Z0-9_\-.]+$/`, Path: []string{"filename"}, Message: "Filename contains invalid characters"}}}
	}
	file, e := s.backups.Download(r.Context(), name)
	if e != nil {
		return e
	}
	return serveMediaWithCache(w, r, file, "private, no-cache, no-transform")
}

// backupUpload 解析 actor/r 的单个 file multipart，保持原空文件与覆盖行为；多文件/错误字段拒绝，成功 w 为 201 空正文。
func (s *Server) backupUpload(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	reader, e := r.MultipartReader()
	if e != nil {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			return &domain.Fault{Kind: domain.Internal, Message: "Failed to upload database backup"}
		}
		return invalidBody()
	}
	var data []byte
	name := ""
	seen := false
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return invalidBody()
		}
		if part.FileName() == "" {
			_, err = io.Copy(io.Discard, part)
			part.Close()
			if err != nil {
				return invalidBody()
			}
			continue
		}
		if part.FormName() != "file" || seen {
			part.Close()
			return &domain.Fault{Kind: domain.Invalid, Message: "Unexpected file field - " + part.FormName()}
		}
		seen = true
		name = path.Base(part.FileName())
		data, err = io.ReadAll(part)
		part.Close()
		if err != nil {
			return invalidBody()
		}
	}
	// 原 UploadedFile 缺失未作 DTO 必填检查，由 service 抛出内部错误。
	if !seen {
		return &domain.Fault{Kind: domain.Internal, Message: "Failed to upload database backup"}
	}
	if e = s.backups.Upload(r.Context(), name, data); e != nil {
		return e
	}
	w.WriteHeader(201)
	return nil
}

// backupDelete 验证 actor/r 的必填字符串数组后删除精确文件；空数组成功，源状态为 200 空正文。
func (s *Server) backupDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		Backups json.RawMessage `json:"backups" nullable:"true"`
	}
	if decode(r, &body) != nil {
		return invalidBody()
	}
	if queueJSONType(body.Backups) != "array" {
		return queueTypeIssue("array", queueJSONType(body.Backups), []string{"backups"})
	}
	var values []json.RawMessage
	if json.Unmarshal(body.Backups, &values) != nil {
		return invalidBody()
	}
	names := make([]string, 0, len(values))
	issues := []map[string]any{}
	for index, value := range values {
		if queueJSONType(value) != "string" {
			issues = append(issues, map[string]any{"expected": "string", "code": "invalid_type", "path": []any{"backups", index}, "message": "Invalid input: expected string, received " + queueJSONType(value)})
			continue
		}
		var name string
		_ = json.Unmarshal(value, &name)
		names = append(names, name)
	}
	// Zod 数组路径保留数字索引，不把索引转成字符串；有任一问题时不进入文件写入层。
	if len(issues) > 0 {
		writeJSON(w, 400, map[string]any{"message": "Validation failed", "errors": issues})
		return nil
	}
	if e := s.backups.Delete(r.Context(), names); e != nil {
		return e
	}
	w.WriteHeader(200)
	return nil
}
