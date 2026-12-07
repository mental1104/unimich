package httpapi

import (
	"encoding/json"
	"fmt"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"strconv"
	"time"
)

// integrityTypes 保留原枚举顺序，错误 DTO 的 values/message 按此顺序编码。
var integrityTypes = []string{"untracked_file", "missing_file", "checksum_mismatch"}

// integrityRoutes 为 r 注册原管理员 maintenance 入口，HEAD 只给文件和 CSV 保留 Express GET 别名。
func (s *Server) integrityRoutes(r chi.Router) {
	s.route(r, "GET", "/api/admin/integrity/summary", "maintenance", true, s.integritySummary)
	s.route(r, "GET", "/api/admin/integrity/report", "maintenance", true, s.integrityReport)
	s.route(r, "DELETE", "/api/admin/integrity/report/{id}", "maintenance", true, s.deleteIntegrityReport)
	for _, method := range []string{"GET", "HEAD"} {
		s.route(r.With(expressFileJSONResponse), method, "/api/admin/integrity/report/{id}/file", "maintenance", true, s.integrityFile)
		s.route(r.With(expressFileJSONResponse), method, "/api/admin/integrity/report/{type}/csv", "maintenance", true, s.integrityCSV)
	}
}

// integritySummary 返回实例各类型真实计数；actor 的管理员与 scope 已先校验。
func (s *Server) integritySummary(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	counts, e := s.integrity.Summary(r.Context())
	if e != nil {
		return faceError(e, "Failed to get integrity report summary")
	}
	writeJSON(w, 200, counts)
	return nil
}

// integrityItemResponse 保留数据库查询实际返回的额外字段，不能仅照 OpenAPI 精简掉关联和 createdAt。
type integrityItemResponse struct {
	ID          string  `json:"id"`
	Type        string  `json:"type"`
	Path        string  `json:"path"`
	AssetID     *string `json:"assetId"`
	FileAssetID *string `json:"fileAssetId"`
	CreatedAt   string  `json:"createdAt"`
}

// integrityReport 按原 type/cursor/limit DTO 查询，非 UUID cursor 仍触发原 500 操作错误。
func (s *Server) integrityReport(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	query := domain.IntegrityQuery{Type: r.URL.Query().Get("type"), Limit: 500}
	issues := []domain.ValidationIssue{}
	if values := r.URL.Query()["type"]; len(values) != 1 || !oneOf(query.Type, integrityTypes...) {
		issues = append(issues, operationEnumIssue(integrityTypes, []any{"type"}))
	}
	if values, ok := r.URL.Query()["cursor"]; ok {
		if len(values) != 1 {
			issues = append(issues, domain.ValidationIssue{Code: "invalid_type", Expected: "string", Path: []string{"cursor"}, Message: "Invalid input: expected string, received array"})
		} else {
			query.Cursor = &values[0]
		}
	}
	if _, ok := r.URL.Query()["limit"]; ok {
		normalized, more := largeQueryInteger(searchQueryValue(r, "limit"), "limit", 0, 9007199254740991)
		var number float64
		_ = json.Unmarshal(normalized, &number)
		if len(more) == 0 && number == 0 {
			zero, no := float64(0), false
			more = []domain.ValidationIssue{{Code: "too_small", Origin: "number", Minimum: &zero, Inclusive: &no, Path: []string{"limit"}, Message: "Too small: expected number to be >0"}}
		}
		for i := range more {
			if more[i].Code == "too_small" && more[i].Origin == "number" {
				no := false
				more[i].Inclusive = &no
				more[i].Message = "Too small: expected number to be >0"
			}
		}
		issues = append(issues, more...)
		query.Limit = int64(number)
	}
	if e := hlsValidation(issues); e != nil {
		return e
	}
	page, e := s.integrity.Page(r.Context(), query)
	if e != nil {
		return faceError(e, "Failed to get integrity report")
	}
	items := make([]integrityItemResponse, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, integrityItemResponse{item.ID, item.Type, item.Path, item.AssetID, item.FileAssetID, dateTime(item.CreatedAt)})
	}
	writeJSON(w, 200, struct {
		Items      []integrityItemResponse `json:"items"`
		NextCursor *string                 `json:"nextCursor,omitempty"`
	}{items, page.NextCursor})
	return nil
}

// integrityID 检查原 v7 参数；普通资产 v4 不能通过此 DTO。
func integrityID(r *http.Request) error {
	id := chi.URLParam(r, "id")
	valid := len(id) == 36 && id[14] == '7'
	if valid {
		candidate := id[:14] + "4" + id[15:]
		valid = validID(candidate)
	}
	if valid {
		return nil
	}
	return &domain.ValidationFault{Issues: []domain.ValidationIssue{{Origin: "string", Code: "invalid_format", Format: "uuid", Pattern: "/^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-7[0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12})$/", Path: []string{"id"}, Message: "Invalid UUID"}}}
}

// integrityFile 下载 r.id 报告登记的原字节；路径不由查询字符串决定，发送错误保持原 404。
func (s *Server) integrityFile(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := integrityID(r); e != nil {
		issue := hlsIssues(e)[0]
		writeJSON(w, 400, struct {
			Message string               `json:"message"`
			Errors  []userImageUUIDIssue `json:"errors"`
		}{"Validation failed", []userImageUUIDIssue{{issue.Origin, issue.Code, issue.Format, issue.Pattern, issue.Path, issue.Message}}})
		return nil
	}
	file, e := s.integrity.File(r.Context(), chi.URLParam(r, "id"))
	if e != nil {
		return e
	}
	w.Header().Set("Content-Disposition", "inline; filename*=UTF-8''"+encodeFilename(file.Name))
	return serveExpressFile(w, r, file, "private, no-cache, no-transform")
}

// deleteIntegrityReport 只处理 r.id 的已授权管理员报告；原默认 200 空正文不代表原片被永久删除。
func (s *Server) deleteIntegrityReport(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := integrityID(r); e != nil {
		return e
	}
	if e := s.integrity.Delete(r.Context(), actor, chi.URLParam(r, "id")); e != nil {
		return faceError(e, "Failed to delete integrity report")
	}
	w.WriteHeader(200)
	return nil
}

// integrityCSV 流式写出 r.type 报告，保留时间戳文件名和原 CSV 字符转义；查询失败后中断连接，不伪造完整文件。
func (s *Server) integrityCSV(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	reportType := chi.URLParam(r, "type")
	if !oneOf(reportType, integrityTypes...) {
		return &domain.ValidationFault{Issues: []domain.ValidationIssue{operationEnumIssue(integrityTypes, []any{"type"})}}
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache, no-transform")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-%s.csv\"", strconv.FormatInt(time.Now().UnixMilli(), 10), reportType))
	if r.Method == "HEAD" {
		w.WriteHeader(200)
		return nil
	}
	// 原 CSV 是流式响应；立即发布头，避免 net/http 将小型结果推断为固定 Content-Length。
	w.WriteHeader(200)
	if e := http.NewResponseController(w).Flush(); e != nil {
		panic(http.ErrAbortHandler)
	}
	if e := s.integrity.CSV(r.Context(), reportType, w); e != nil {
		panic(http.ErrAbortHandler)
	}
	return nil
}
