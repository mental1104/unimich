package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// photoEditObject 在HTTP边界保留原Zod对象错误，不接受null/数组；缺失请求体由调用者转换为空对象。
func photoEditObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	if queueJSONType(raw) != "object" {
		return nil, hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
	}
	var object map[string]json.RawMessage
	if e := json.Unmarshal(raw, &object); e != nil {
		return nil, e
	}
	return object, nil
}

// photoEditGenerate 校验原v4资产参数及可选trimmed direction，成功返回原201pending版本。
func (s *Server) photoEditGenerate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	raw := json.RawMessage(`{}`)
	if r.Body != nil {
		data, e := io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
		if e != nil {
			return e
		}
		if len(data) > 0 {
			raw = data
		}
	}
	object, e := photoEditObject(raw)
	if e != nil {
		return e
	}
	direction := ""
	if value, ok := object["direction"]; ok {
		parsed, issues := smartText(value, "direction", true, 0, 1000)
		if e = hlsValidation(issues); e != nil {
			return e
		}
		direction = *parsed
	}
	row, e := s.photoEditWriter.Generate(r.Context(), actor, chi.URLParam(r, "id"), direction)
	if e != nil {
		return panoramaError(e, "Failed to generate")
	}
	return writePhotoEditJSON(w, 201, photoEditVersionDTO(row))
}

// photoEditMultipart 有界接收原单文件/三个字段；字段内容上限沿用Multer默认1MiB，文件只留当前请求内存。
// 返回文件名来自原Content-Disposition，尚未用于任何路径；重复字段保留为数组供Zod拒绝。
func photoEditMultipart(r *http.Request) (map[string]json.RawMessage, string, []byte, error) {
	fields := map[string]json.RawMessage{}
	filename := ""
	var input []byte
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/") {
		var raw []byte
		var e error
		if r.Body != nil {
			raw, e = io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
		}
		if e != nil {
			return nil, "", nil, e
		}
		object, e := photoEditObject(raw)
		if e != nil {
			return nil, "", nil, e
		}
		return object, "", nil, nil
	}
	// 原Multer在拒绝后继续消费当前请求流；先读完剩余multipart，避免关闭连接时TCP重置吞掉错误封套。
	// 此处只丢弃当前请求字节，不再解析字段、启动任务或写文件；客户端断线时Body读取随连接结束。
	defer func() { _, _ = io.Copy(io.Discard, r.Body) }()
	reader, e := r.MultipartReader()
	if e != nil {
		return nil, "", nil, &domain.Fault{Kind: domain.Invalid, Message: "Multipart: Boundary not found"}
	}
	count, files := 0, 0
	for {
		part, e := reader.NextPart()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return nil, "", nil, &domain.Fault{Kind: domain.Invalid, Message: "Unexpected end of form"}
		}
		_, parameters, _ := mime.ParseMediaType(photoEditHeaderText(part.Header.Get("Content-Disposition")))
		name := photoEditFormName(parameters["name"])
		original, hasFile := parameters["filename"]
		original = photoEditFormName(original)
		if hasFile && original != "" {
			files++
			if files > 1 {
				return nil, "", nil, &domain.Fault{Kind: domain.Invalid, Message: "Too many files"}
			}
			if name != "file" {
				return nil, "", nil, &domain.Fault{Kind: domain.Invalid, Message: "Unexpected file field - " + name}
			}
			data, e := io.ReadAll(io.LimitReader(part, 32*1024*1024+1))
			if e != nil {
				return nil, "", nil, e
			}
			// 原Multer 2.4把fileSize+1交给Busboy，因此允许恰好32MiB；超限后不再解析后续业务字段。
			if len(data) > 32*1024*1024 {
				return nil, "", nil, &domain.Fault{Kind: domain.TooLarge, Message: "File too large"}
			}
			_ = part.Close()
			filename, input = original, data
			continue
		}
		if hasFile {
			_ = part.Close()
			continue
		}
		count++
		if count > 3 {
			return nil, "", nil, &domain.Fault{Kind: domain.Invalid, Message: "Too many fields"}
		}
		data, e := io.ReadAll(io.LimitReader(part, 1024*1024+1))
		if e != nil {
			return nil, "", nil, e
		}
		if len(data) >= 1024*1024 {
			return nil, "", nil, &domain.Fault{Kind: domain.Invalid, Message: "Field value too long - " + name}
		}
		_ = part.Close()
		appendPhotoEditField(fields, name, string(data))
	}
	return fields, filename, input, nil
}

// photoEditUpload 保留Multer先于参数/DTO校验的顺序，验证父版UUID、软件枚举和备注后交给用例写独立目录。
func (s *Server) photoEditUpload(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	object, filename, input, e := photoEditMultipart(r)
	if e != nil {
		return e
	}
	if e = hlsUUIDs(r, "id"); e != nil {
		return e
	}
	issues := []domain.ValidationIssue{}
	var parent *string
	if value, ok := object["parentId"]; ok {
		var text string
		if queueJSONType(value) != "string" {
			issues = append(issues, operationTypeIssue("string", value, []any{"parentId"}))
		} else {
			_ = json.Unmarshal(value, &text)
			if !presetUUIDPattern.MatchString(text) {
				issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "uuid", Pattern: "/" + presetUUIDPattern.String() + "/", Path: []string{"parentId"}, Message: "Invalid UUID"})
			} else {
				parent = &text
			}
		}
	}
	editor := ""
	_ = json.Unmarshal(object["editor"], &editor)
	if !oneOf(editor, "lightroom", "snapseed", "photomator", "other") {
		issues = append(issues, operationEnumIssue([]string{"lightroom", "snapseed", "photomator", "other"}, []any{"editor"}))
	}
	note := ""
	if value, ok := object["note"]; ok {
		parsed, failures := smartText(value, "note", true, 0, 200)
		issues = append(issues, failures...)
		if parsed != nil {
			note = *parsed
		}
	}
	if e = hlsValidation(issues); e != nil {
		return e
	}
	row, e := s.photoEditWriter.Upload(r.Context(), actor, chi.URLParam(r, "id"), parent, editor, note, filename, input)
	if e != nil {
		return panoramaError(e, "Failed to upload")
	}
	return writePhotoEditJSON(w, 201, photoEditVersionDTO(row))
}

// photoEditRetry 按原通用UUID参数校验后重新受理失败版本；ready/active版本复用现有状态。
func (s *Server) photoEditRetry(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := photoEditParams(r, false); e != nil {
		return e
	}
	row, e := s.photoEditWriter.Retry(r.Context(), actor, chi.URLParam(r, "assetId"), chi.URLParam(r, "id"))
	if e != nil {
		return panoramaError(e, "Failed to retry")
	}
	return writePhotoEditJSON(w, 201, photoEditVersionDTO(row))
}
