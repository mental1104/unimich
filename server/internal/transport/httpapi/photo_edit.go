package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// photoEditVersionResponse 是原公开版本投影，显式保留nullable字段，永不输出ownerId或磁盘路径。
type photoEditVersionResponse struct {
	ID          string                    `json:"id"`
	AssetID     string                    `json:"assetId"`
	AssetName   string                    `json:"assetName"`
	ParentID    *string                   `json:"parentId"`
	Kind        string                    `json:"kind"`
	Editor      *string                   `json:"editor"`
	Filename    string                    `json:"filename"`
	Extension   string                    `json:"extension"`
	Note        string                    `json:"note"`
	State       string                    `json:"state"`
	CommittedAt *string                   `json:"committedAt"`
	CreatedAt   string                    `json:"createdAt"`
	Analyzing   bool                      `json:"analyzing"`
	Progress    *domain.PhotoEditProgress `json:"progress,omitempty"`
}

// photoEditProjectResponse 保留原片当前名称与最后版本创建时间，不输出所有者。
type photoEditProjectResponse struct {
	AssetID   string `json:"assetId"`
	AssetName string `json:"assetName"`
	UpdatedAt string `json:"updatedAt"`
}

// photoEditVersionDTO 将已授权row的时间转为原JS毫秒UTC；只读迁移不启动或恢复后台任务。
func photoEditVersionDTO(row domain.PhotoEditVersion) photoEditVersionResponse {
	var committed *string
	if row.CommittedAt != nil {
		value := dateTime(*row.CommittedAt)
		committed = &value
	}
	return photoEditVersionResponse{ID: row.ID, AssetID: row.AssetID, AssetName: row.AssetName, ParentID: row.ParentID, Kind: row.Kind, Editor: row.Editor, Filename: row.Filename, Extension: row.Extension, Note: row.Note, State: row.State, CommittedAt: committed, CreatedAt: dateTime(row.CreatedAt), Analyzing: row.Progress != nil, Progress: row.Progress}
}

// photoEditRoutes 注册原八个工作台操作及Express HEAD别名，写入仍使用原asset.read范围。
func (s *Server) photoEditRoutes(r chi.Router) {
	// 原Express紧凑JSON封套已在全景对照中冻结；StreamableFile则直接透传，不使用sendFile的Range分支。
	r = r.With(photoEditResponses)
	s.route(r, "POST", "/api/fork/photo-edit-advice/assets/{id}/generate", "asset.read", false, s.photoEditGenerate)
	s.route(r, "POST", "/api/fork/photo-edit-advice/assets/{id}/versions", "asset.read", false, s.photoEditUpload)
	s.route(r, "POST", "/api/fork/photo-edit-advice/assets/{assetId}/versions/{id}/retry", "asset.read", false, s.photoEditRetry)
	s.route(r, "POST", "/api/fork/photo-edit-advice/assets/{assetId}/versions/{id}/commit", "asset.upload", false, s.photoEditCommit)
	s.route(r, "POST", "/api/fork/photo-edit-advice/assets/{assetId}/versions/{id}/apply-original", "asset.upload", false, s.photoEditApplyOriginal)
	s.route(r, "GET", "/api/fork/photo-edit-advice/assets/{id}/content-revision", "asset.read", false, s.photoEditContentRevision)
	for _, method := range []string{"GET", "HEAD"} {
		s.route(r, method, "/api/fork/photo-edit-advice", "asset.read", false, s.photoEditProjects)
		s.route(r, method, "/api/fork/photo-edit-advice/assets/{id}", "asset.read", false, s.photoEditList)
		s.route(r, method, "/api/fork/photo-edit-advice/assets/{assetId}/versions/{id}", "asset.read", false, s.photoEditGet)
		s.route(r, method, "/api/fork/photo-edit-advice/assets/{assetId}/versions/{id}/files/{file}", "asset.read", false, s.photoEditFile)
	}
}

// photoEditProjects 在r上下文中读取actor的状态和已存项目，根配置为空时仍返回空列表。
func (s *Server) photoEditProjects(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	enabled, analysis, rows, e := s.photoEdit.Projects(r.Context(), actor)
	if e != nil {
		return panoramaError(e, "Failed to projects")
	}
	projects := make([]photoEditProjectResponse, 0, len(rows))
	for _, row := range rows {
		projects = append(projects, photoEditProjectResponse{AssetID: row.AssetID, AssetName: row.AssetName, UpdatedAt: dateTime(row.UpdatedAt)})
	}
	return writePhotoEditJSON(w, 200, struct {
		Enabled         bool                       `json:"enabled"`
		AnalysisEnabled bool                       `json:"analysisEnabled"`
		Projects        []photoEditProjectResponse `json:"projects"`
	}{enabled, analysis, projects})
}

// photoEditList 按原v4管道检查r的原片参数，再读取actor的历史；失败也保留私有缓存头。
func (s *Server) photoEditList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	id := chi.URLParam(r, "id")
	name, rows, e := s.photoEdit.List(r.Context(), actor, id)
	if e != nil {
		return panoramaError(e, "Failed to list")
	}
	versions := make([]photoEditVersionResponse, 0, len(rows))
	for _, row := range rows {
		versions = append(versions, photoEditVersionDTO(row))
	}
	return writePhotoEditJSON(w, 200, struct {
		AssetID   string                     `json:"assetId"`
		AssetName string                     `json:"assetName"`
		Versions  []photoEditVersionResponse `json:"versions"`
	}{id, name, versions})
}

// photoEditParams 在r上执行原通用z.uuid及可选file枚举，按assetId/id/file顺序返回全部问题。
func photoEditParams(r *http.Request, withFile bool) error {
	issues := []domain.ValidationIssue{}
	for _, field := range []string{"assetId", "id"} {
		if !presetUUIDPattern.MatchString(chi.URLParam(r, field)) {
			issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "uuid", Pattern: "/" + presetUUIDPattern.String() + "/", Path: []string{field}, Message: "Invalid UUID"})
		}
	}
	if withFile {
		allowed := []string{"original", "preview", "image", "annotation", "report"}
		value := chi.URLParam(r, "file")
		valid := false
		for _, item := range allowed {
			if item == value {
				valid = true
				break
			}
		}
		if !valid {
			issues = append(issues, domain.ValidationIssue{Code: "invalid_value", Values: allowed, Path: []string{"file"}, Message: `Invalid option: expected one of "` + strings.Join(allowed, `"|"`) + `"`})
		}
	}
	return hlsValidation(issues)
}

// photoEditGet 在r上下文重新校验actor/原片/版本，并只在ready时读取已有报告。
func (s *Server) photoEditGet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	if e := photoEditParams(r, false); e != nil {
		return e
	}
	row, report, e := s.photoEdit.Get(r.Context(), actor, chi.URLParam(r, "assetId"), chi.URLParam(r, "id"))
	if e != nil {
		return panoramaError(e, "Failed to get")
	}
	return writePhotoEditJSON(w, 200, struct {
		photoEditVersionResponse
		Report json.RawMessage `json:"report"`
	}{photoEditVersionDTO(row), report})
}

// photoEditFile 向w写原StreamableFile固定头和完整字节；不实现原入口没有的Range、ETag或文件缓存。
// r/actor每次重新授权；成功打开的流由本方法关闭，HEAD只返回相同头，客户端断开后结束复制。
func (s *Server) photoEditFile(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if e := photoEditParams(r, true); e != nil {
		return e
	}
	file, disposition, e := s.photoEdit.File(r.Context(), actor, chi.URLParam(r, "assetId"), chi.URLParam(r, "id"), chi.URLParam(r, "file"))
	if e != nil {
		return panoramaError(e, "Failed to file")
	}
	defer file.Stream.Close()
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Content-Length", strconv.FormatInt(file.Stat.Size, 10))
	w.Header().Set("Content-Disposition", disposition)
	if strings.HasPrefix(file.ContentType, "text/") {
		w.Header().Set("Vary", "Accept-Encoding")
	}
	var compressed io.WriteCloser
	if strings.HasPrefix(file.ContentType, "text/") {
		compressed = photoEditCompression(w, r, file.Stat.Size)
	}
	w.WriteHeader(200)
	if compressed != nil {
		// 原压缩StreamableFile没有Content-Length；提前发布头后按流写出。
		_ = http.NewResponseController(w).Flush()
	}
	if r.Method != "HEAD" {
		if compressed != nil {
			_, _ = io.Copy(compressed, file.Stream)
			_ = compressed.Close()
		} else {
			_, _ = io.Copy(w, file.Stream)
		}
	}
	return nil
}

// photoEditCommit 在r上下文验证actor/参数后显式提交，原POST使用201，不新增私有缓存装饰头。
func (s *Server) photoEditCommit(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := photoEditParams(r, false); e != nil {
		return e
	}
	row, e := s.photoEditCommitter.Commit(r.Context(), actor, chi.URLParam(r, "assetId"), chi.URLParam(r, "id"))
	if e != nil {
		return panoramaError(e, "Failed to commit")
	}
	return writePhotoEditJSON(w, 201, photoEditVersionDTO(row))
}

// photoEditContentRevision 为明确替换操作返回 CAS 版本，不改变原工作台列表契约。
func (s *Server) photoEditContentRevision(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if err := hlsUUIDs(r, "id"); err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	revision, sourceVersion, err := s.photoEditCommitter.OriginalRevision(r.Context(), actor, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"revision": revision, "sourceVersion": sourceVersion})
	return nil
}

// photoEditApplyOriginal 只接受明确的期望版本；旧编辑/入栈入口继续保持原语义。
func (s *Server) photoEditApplyOriginal(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if err := photoEditParams(r, false); err != nil {
		return err
	}
	var body struct {
		ExpectedRevision *int64 `json:"expectedRevision" required:"true"`
		OperationID      string `json:"operationId" required:"true"`
		SourceVersion    string `json:"sourceVersion"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.ExpectedRevision == nil || *body.ExpectedRevision < 0 || !presetUUIDPattern.MatchString(body.OperationID) {
		return invalidBody()
	}
	row, err := s.photoEditCommitter.ReplaceOriginal(r.Context(), actor, chi.URLParam(r, "assetId"), chi.URLParam(r, "id"), body.OperationID, body.SourceVersion, *body.ExpectedRevision)
	if err != nil {
		return err
	}
	return writePhotoEditJSON(w, 201, photoEditVersionDTO(row))
}
