package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// faceBatchReassign 校验原 data 数组、必需 UUIDv4 与可选 userId，剔除未知属性后按输入顺序返回人物快照。
func (s *Server) faceBatchReassign(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return hlsValidation([]domain.ValidationIssue{operationUUIDIssue([]any{"id"})})
	}
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	raw := body["data"]
	if queueJSONType(raw) != "array" {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("array", raw, []any{"data"})})
	}
	var rows []json.RawMessage
	_ = json.Unmarshal(raw, &rows)
	items := make([]application.FaceAssignment, 0, len(rows))
	issues := []domain.ValidationIssue{}
	for i, row := range rows {
		if queueJSONType(row) != "object" {
			issues = append(issues, operationTypeIssue("object", row, []any{"data", i}))
			continue
		}
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(row, &fields)
		item := application.FaceAssignment{}
		for _, key := range []string{"personId", "assetId", "userId"} {
			value, exists := fields[key]
			if key == "userId" && !exists {
				continue
			}
			path := []any{"data", i, key}
			if queueJSONType(value) != "string" {
				issues = append(issues, operationTypeIssue("string", value, path))
				continue
			}
			var text string
			_ = json.Unmarshal(value, &text)
			if !validID(text) {
				issues = append(issues, operationUUIDIssue(path))
			}
			switch key {
			case "personId":
				item.PersonID = text
			case "assetId":
				item.AssetID = text
			case "userId":
				item.OwnerID = text
			}
		}
		items = append(items, item)
	}
	if len(issues) > 0 {
		return hlsValidation(issues)
	}
	people, e := s.faces.ReassignBatch(r.Context(), actor, id, items)
	if e != nil {
		return faceError(e, "Failed to reassign faces")
	}
	out := make([]map[string]any, 0, len(people))
	for _, person := range people {
		out = append(out, personDTO(person))
	}
	writeJSON(w, 200, out)
	return nil
}
